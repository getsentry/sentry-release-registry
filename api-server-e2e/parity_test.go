package e2e

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// TestParity sends every request in the corpus to the Python server and to
// the Go server, both serving this repository, and fails for every pair of
// responses that differ, other than as listed in differences_test.go.
func TestParity(t *testing.T) {
	python, golang := targetNamed(t, "python"), targetNamed(t, "go")
	requests := corpus("..")

	type result struct {
		diff, intended string
		err            error
	}
	results := make([]result, len(requests))
	next := make(chan int)
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			for i := range next {
				rq := requests[i]
				want, err := fetch(python.live, rq)
				if err != nil {
					// Under load the Python server now and then sends
					// something that is not HTTP. Once more.
					want, err = fetch(python.live, rq)
				}
				if err != nil {
					results[i].err = fmt.Errorf("python: %w", err)
					continue
				}
				got, err := fetch(golang.live, rq)
				if err != nil {
					results[i].err = fmt.Errorf("go: %w", err)
					continue
				}
				if d := diff(want, got); d != "" {
					results[i] = result{diff: d, intended: intendedDifference(rq, want, got)}
				}
			}
		})
	}
	for i := range requests {
		next <- i
	}
	close(next)
	workers.Wait()

	intended := map[string]int{}
	failed := 0
	for i, r := range results {
		switch {
		case r.err != nil:
			failed++
			t.Errorf("%s: %v", requests[i], r.err)
		case r.intended != "":
			intended[r.intended]++
		case r.diff != "":
			if failed++; failed <= 50 {
				t.Errorf("%s (want is python, got is go)\n%s", requests[i], r.diff)
			}
		}
	}
	t.Logf("%d requests, %d differ", len(requests), failed)
	for _, reason := range slices.Sorted(maps.Keys(intended)) {
		t.Logf("%d differ as intended: %s", intended[reason], reason)
	}
}

// intendedDifference says which of the differences in differences_test.go
// explains why two responses differ, or returns "" if none does.
func intendedDifference(rq request, python, golang *response) string {
	p, query, _ := strings.Cut(rq.path, "?")
	switch {
	case python.status == 500 && golang.status == 404 && strings.Contains(query, "response=download"):
		return "download from an app version that lists no files"
	case python.status == 500 && golang.status == 404 && strings.HasPrefix(p, "/marketing-slugs/"):
		return "marketing slug that is not a definition"
	case python.status == 500 && golang.status == 404 && len(p) > 255:
		return "name that is too long for a file"
	case python.status == 404 && path.Clean(p) != p && !strings.HasSuffix(p, "/"):
		return "path that is not in its simplest form"
	}
	return ""
}

// corpus returns requests for everything in the registry at root: every
// version of every package, SDK, app and AWS Lambda layer, every download,
// and requests that are odd or wrong.
func corpus(root string) []request {
	var requests []request
	add := func(paths ...string) {
		for _, p := range paths {
			requests = append(requests, get(p))
		}
	}

	for _, p := range []string{"/healthz", "/sdks", "/packages", "/apps", "/marketing-slugs",
		"/aws-lambda-layers", "/aws-lambda-layers/index", "/"} {
		add(p, p+"?", p+"?strict=1", p+"?strict=TRUE", p+"?strict=yes&strict=0", p+"?strict=no", p+"?x", p+"/")
	}

	for _, name := range packageNames(root) {
		registry, pkg, _ := strings.Cut(name, ":")
		prefix := "/packages/" + name
		add(prefix+"/versions", prefix+"/does-not-exist", prefix+"/versions/",
			// ":" works as a separator too.
			"/packages/"+registry+":"+strings.ReplaceAll(pkg, "/", ":")+"/latest")
		for _, version := range versionFiles(root, "packages", registry, pkg) {
			add(prefix + "/" + version)
		}
	}

	for _, sdk := range dirNames(root, "sdks") {
		prefix := "/sdks/" + sdk
		add(prefix+"/versions", prefix+"/latest", prefix+"/does-not-exist")
		// Every version is requested above, as a package. Here, a few.
		if versions := versionFiles(root, "sdks", sdk); len(versions) > 0 {
			add(prefix+"/"+versions[0], prefix+"/"+versions[len(versions)-1])
		}
	}

	var slugs map[string]json.RawMessage
	readJSON(filepath.Join(root, "misc", "marketing-slugs.json"), &slugs)
	for _, slug := range slices.Sorted(maps.Keys(slugs)) {
		add("/marketing-slugs/" + url.PathEscape(slug))
	}
	add("/marketing-slugs/does-not-exist")

	for _, app := range dirNames(root, "apps") {
		prefix := "/apps/" + app
		add(prefix+"/does-not-exist", prefix+"/latest?response=download")
		for _, version := range versionFiles(root, "apps", app) {
			add(prefix + "/" + version)
			add(downloads(root, app, version)...)
		}
	}

	for _, runtime := range dirNames(root, "aws-lambda-layers") {
		prefix := "/aws-lambda-layers/" + runtime
		add(prefix+"/versions", prefix+"/does-not-exist")
		for _, version := range versionFiles(root, "aws-lambda-layers", runtime) {
			add(prefix + "/" + version)
		}
	}
	add("/aws-lambda-layers/does-not-exist/versions", "/aws-lambda-layers/does-not-exist/latest")

	// Paths that are not in their simplest form, or do not match a route.
	add("//sdks", "///sdks", "/sdks//", "//sdks/sentry.python/latest",
		"/sdks//sentry.python/latest", "/sdks//sentry.python//latest?a=1&b=%20c",
		"/packages//npm:@sentry/browser/latest", "/packages/npm:@sentry//browser/latest",
		"/packages/npm:@sentry/browser//latest", "/aws-lambda-layers//python/latest",
		"/apps//sentry-cli/latest?response=download", "/apps/./latest", "/apps/../latest",
		"/sdks/../latest", "/sdks/sentry.python/..", "/packages/npm:@sentry/./browser/latest",
		"/packages/npm:sentry/../../../etc/latest", "/marketing-slugs/..",
		"/apps/sentry-cli/latest/", "/sdks/sentry.python/versions/", "/sdks/sentry.python",
		"/apps/sentry-cli", "/packages/npm:@sentry", "/static/x")
	// Names that are not names of files in the registry.
	add("/apps/sentry-cli%00/latest", "/apps/a%0Ab/latest", "/apps/%ff/latest", "/apps/%2E%2E/latest",
		"/packages/:foo/latest", "/packages/npm:/etc/versions", "/packages/npm:/latest",
		"/packages/nocolon/latest", "/packages/npm:"+strings.Repeat("a", 300)+"/latest",
		"/packages/npm:@sentry%2F..%2F..%2F..%2Fapps%2Fsentry-cli/latest",
		"/packages/npm:..:..:apps:sentry-cli/latest",
		"/packages/npm:@sentry/browser/..%2F..%2F..%2F..%2Fapps%2Fsentry-cli%2Flatest",
		"/sdks/..%2Fapps%2Fsentry-cli/latest", "/sdks/sentry.python/..%2F..%2Fmisc%2Fmarketing-slugs",
		"/apps/..%2Fmisc/marketing-slugs", "/apps/sentry-cli/..%2F..%2Fmisc%2Fmarketing-slugs",
		"/aws-lambda-layers/python/..%2Fnode%2Flatest")
	// Encodings of names that are.
	add("/packages/npm%3A%40sentry%2Fbrowser/latest", "/packages/npm:@sentry%2Fbrowser/versions",
		"/sdks/sentry%2Epython/latest", "/sdks/sentry.python/latest?strict=%ff")
	// Download parameters.
	cli := "/apps/sentry-cli/latest?response=download"
	add(cli+"&arch=x86_64&platform=Linux", cli+"&arch=x86_64&package=sentry-cli",
		cli+"&arch=&platform=&package=", cli+"&arch=x86+64&platform=Linux&package=sentry-cli",
		cli+"&response=json&arch=x86_64&platform=Linux&package=sentry-cli",
		"/apps/sentry-cli/latest?response=Download&arch=x86_64&platform=Linux&package=sentry-cli",
		"/apps/sentry-cli/4.1.0?response=download&platform=Linux&arch=x86_64&package=sentry_cli")

	for _, method := range []string{"POST", "PUT", "DELETE", "PATCH", "OPTIONS", "HEAD", "PROPFIND"} {
		for _, p := range []string{"/apps", "/nope", "/sdks/sentry.python/latest", "/sdks/sentry.nope/latest",
			"/aws-lambda-layers", "/sdks//x/y", "/healthz"} {
			requests = append(requests, request{method, p})
		}
	}
	return requests
}

// downloads returns download requests for an app version: for each of its
// files in three spellings, and for the names sentry-cli used to have.
func downloads(root, app, version string) []string {
	var info struct {
		FileURLs map[string]string `json:"file_urls"`
	}
	readJSON(filepath.Join(root, "apps", app, version+".json"), &info)

	var paths []string
	add := func(pkg, platform, arch string) {
		query := url.Values{"response": {"download"}, "package": {pkg}, "platform": {platform}, "arch": {arch}}
		if p := "/apps/" + app + "/" + version + "?" + query.Encode(); !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	for _, file := range slices.Sorted(maps.Keys(info.FileURLs)) {
		parts := strings.Split(strings.TrimSuffix(strings.ToLower(file), ".exe"), "-")
		if len(parts) < 3 {
			continue
		}
		pkg := strings.Join(parts[:len(parts)-2], "-")
		platform, arch := parts[len(parts)-2], parts[len(parts)-1]
		add(pkg, platform, arch)
		add(strings.ToUpper(pkg), strings.ToUpper(platform[:1])+platform[1:], strings.ReplaceAll(arch, "-", "_"))
		add(strings.ReplaceAll(pkg, "-", "_"), platform, strings.ToUpper(arch))
	}
	for _, platform := range []string{"Linux", "Darwin", "Windows", "linux", "FreeBSD"} {
		for _, arch := range []string{"x86_64", "x86-64", "amd64", "aarch64", "arm64", "universal", "i686", "armv7", "x64"} {
			add("sentry-cli", platform, arch)
		}
	}
	return paths
}

// packageNames lists the packages in a registry as "<registry>:<name>".
func packageNames(root string) []string {
	var names []string
	for _, registry := range dirNames(root, "packages") {
		for _, item := range dirNames(root, "packages", registry) {
			if _, err := os.Stat(filepath.Join(root, "packages", registry, item, "__NAMESPACE__")); err != nil {
				names = append(names, registry+":"+item)
				continue
			}
			for _, pkg := range dirNames(root, "packages", registry, item) {
				if pkg != "__NAMESPACE__" {
					names = append(names, registry+":"+item+"/"+pkg)
				}
			}
		}
	}
	return names
}

func dirNames(elem ...string) []string {
	entries, err := os.ReadDir(filepath.Join(elem...))
	if err != nil {
		panic(err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names
}

// versionFiles lists the JSON files in a folder, without ".json".
func versionFiles(elem ...string) []string {
	var versions []string
	for _, name := range dirNames(elem...) {
		if version, ok := strings.CutSuffix(name, ".json"); ok {
			versions = append(versions, version)
		}
	}
	return versions
}

func readJSON(file string, v any) {
	data, err := os.ReadFile(file)
	if err != nil {
		panic(err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		panic(fmt.Errorf("%s: %w", file, err))
	}
}
