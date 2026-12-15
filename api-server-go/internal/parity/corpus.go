// Package parity compares two running API servers request by request. It
// is how the Go server is checked against the Python one it replaces.
package parity

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Request is one request to send to both servers.
type Request struct {
	Method string
	Path   string // raw request target: path and query, as sent on the wire
	Header map[string]string
}

// Corpus builds requests covering every route over the data in root, plus
// error cases. Requests are in a fixed order; the servers' caches only stay
// comparable if both see the same sequence.
func Corpus(root string) []Request {
	var reqs []Request
	get := func(paths ...string) {
		for _, p := range paths {
			reqs = append(reqs, Request{Method: "GET", Path: p})
		}
	}

	// Top-level routes, twice each so the second response comes from the
	// cache, plus query strings, which bypass it.
	for _, p := range []string{"/healthz", "/sdks", "/packages", "/apps", "/marketing-slugs",
		"/aws-lambda-layers", "/aws-lambda-layers/index", "/"} {
		get(p, p, p+"?", p+"?strict=1", p+"?strict=TRUE", p+"?strict=yes&strict=0", p+"?x", p+"?=")
	}

	// Packages: every version file of every package, both by registry
	// path and with ":" as the separator, plus /versions.
	for _, name := range packageNames(root) {
		reg, pkg, _ := strings.Cut(name, ":")
		dir := filepath.Join(root, "packages", reg, pkg)
		get("/packages/"+name+"/versions", "/packages/"+reg+":"+strings.ReplaceAll(pkg, "/", ":")+"/latest")
		for _, v := range jsonFiles(dir) {
			get("/packages/" + name + "/" + v)
		}
		get("/packages/"+name+"/does-not-exist", "/packages/"+name+"/versions/")
	}

	// SDKs.
	for _, sdk := range dirNames(filepath.Join(root, "sdks")) {
		get("/sdks/"+sdk+"/versions", "/sdks/"+sdk+"/latest", "/sdks/"+sdk+"/does-not-exist")
		for _, v := range firstAndLast(jsonFiles(filepath.Join(root, "sdks", sdk)), 5) {
			get("/sdks/" + sdk + "/" + v)
		}
	}

	// Marketing slugs, including keys whose values are not definitions.
	var slugs map[string]any
	if data, err := os.ReadFile(filepath.Join(root, "misc", "marketing-slugs.json")); err == nil {
		_ = json.Unmarshal(data, &slugs)
	}
	for _, slug := range sortedKeys(slugs) {
		get("/marketing-slugs/" + url.PathEscape(slug))
	}
	get("/marketing-slugs/does-not-exist")

	// Apps: every version, and download redirects for every file each
	// version lists, in several spellings, plus the legacy sentry-cli names.
	for _, app := range dirNames(filepath.Join(root, "apps")) {
		get("/apps/"+app+"/does-not-exist", "/apps/"+app+"/latest?response=download")
		for _, v := range jsonFiles(filepath.Join(root, "apps", app)) {
			get("/apps/" + app + "/" + v)
			reqs = append(reqs, downloadRequests(root, app, v)...)
		}
	}

	// AWS Lambda layers.
	for _, runtime := range dirNames(filepath.Join(root, "aws-lambda-layers")) {
		get("/aws-lambda-layers/"+runtime+"/versions", "/aws-lambda-layers/"+runtime+"/base",
			"/aws-lambda-layers/"+runtime+"/does-not-exist")
		for _, v := range jsonFiles(filepath.Join(root, "aws-lambda-layers", runtime)) {
			get("/aws-lambda-layers/" + runtime + "/" + v)
		}
	}
	get("/aws-lambda-layers/does-not-exist/versions", "/aws-lambda-layers/does-not-exist/latest")

	reqs = append(reqs, edgeCases()...)
	return reqs
}

func downloadRequests(root, app, version string) []Request {
	data, err := os.ReadFile(filepath.Join(root, "apps", app, version+".json"))
	if err != nil {
		return nil
	}
	var info struct {
		FileURLs map[string]string `json:"file_urls"`
	}
	if json.Unmarshal(data, &info) != nil {
		return nil
	}
	var reqs []Request
	seen := map[string]bool{}
	add := func(pkg, platform, arch string) {
		q := url.Values{"response": {"download"}, "package": {pkg}, "platform": {platform}, "arch": {arch}}
		p := "/apps/" + app + "/" + version + "?" + q.Encode()
		if !seen[p] {
			seen[p] = true
			reqs = append(reqs, Request{Method: "GET", Path: p})
		}
	}
	for _, key := range sortedKeys(info.FileURLs) {
		name := strings.TrimSuffix(strings.ToLower(key), ".exe")
		parts := strings.Split(name, "-")
		if len(parts) < 3 {
			continue
		}
		pkg := strings.Join(parts[:len(parts)-2], "-")
		platform, arch := parts[len(parts)-2], parts[len(parts)-1]
		add(pkg, platform, arch)
		add(strings.ToUpper(pkg), strings.Title(platform), strings.ReplaceAll(arch, "-", "_"))
		add(strings.ReplaceAll(pkg, "-", "_"), platform, strings.ToUpper(arch))
	}
	for _, platform := range []string{"Linux", "Darwin", "Windows", "linux", "FreeBSD"} {
		for _, arch := range []string{"x86_64", "x86-64", "amd64", "aarch64", "arm64", "universal", "i686", "armv7", "x64"} {
			add("sentry-cli", platform, arch)
		}
	}
	return reqs
}

// edgeCases exercise routing, methods, encodings and error handling.
func edgeCases() []Request {
	var reqs []Request
	get := func(paths ...string) {
		for _, p := range paths {
			reqs = append(reqs, Request{Method: "GET", Path: p})
		}
	}
	get(
		// Repeated and trailing slashes: 308 to the merged URL, or 404.
		"//sdks", "///sdks", "/sdks/", "/sdks//", "//sdks/sentry.python/latest",
		"/sdks//sentry.python/latest", "/sdks//sentry.python//latest?a=1&b=%20c",
		"/packages//npm:@sentry/browser/latest", "/packages/npm:@sentry//browser/latest",
		"/packages/npm:@sentry/browser//latest", "/packages/npm:@sentry///browser/latest",
		"/aws-lambda-layers//python/latest", "/aws-lambda-layers/",
		"/apps/sentry-cli/latest/", "/sdks/sentry.python/versions/", "/sdks//%7e%20x/y",
		"/apps//sentry-cli/latest?response=download",
		// Invalid path components: 404, never a file outside the registry.
		"/apps/sentry-cli%00/latest", "/apps/../latest", "/apps/./latest", "/packages/:foo/latest",
		"/packages/npm:sentry/../../../etc/latest", "/packages/npm:/etc/versions",
		"/packages/npm:@sentry/./browser/latest", "/packages/nocolon/latest", "/packages/npm:/latest",
		"/sdks/../latest", "/sdks/sentry.python/..", "/packages/npm:@sentry/browser/..",
		"/marketing-slugs/..", "/aws-lambda-layers/../latest",
		"/packages/npm:"+strings.Repeat("a", 300)+"/latest",
		// Encodings.
		"/packages/npm%3A%40sentry%2Fbrowser/latest", "/packages/npm:@sentry%2Fbrowser/versions",
		"/sdks/sentry%2Epython/latest", "/apps/%ff/latest", "/apps/a%0Ab/latest",
		"/sdks//caf%C3%A9/x", "/sdks/sentry.python/latest?strict=%ff",
		// Download parameters.
		"/apps/sentry-cli/latest?response=download&arch=x86_64&platform=Linux",
		"/apps/sentry-cli/latest?response=download&arch=x86_64&package=sentry-cli",
		"/apps/sentry-cli/latest?response=Download&arch=x86_64&platform=Linux&package=sentry-cli",
		"/apps/sentry-cli/latest?response=download&response=json&arch=x86_64&platform=Linux&package=sentry-cli",
		"/apps/sentry-cli/latest?response=download&arch=x86+64&platform=Linux&package=sentry-cli",
		"/apps/sentry-cli/latest?response=download&arch=&platform=&package=",
		"/apps/sentry-cli/latest?response=download;arch=x86_64",
		"/apps/sentry-cli/2.0.0?response=download&platform=windows&arch=x86-64&package=sentry-cli",
		"/apps/sentry-cli/4.1.0?response=download&platform=Linux&arch=x86_64&package=sentry_cli",
	)
	// Methods. OPTIONS is answered as a CORS preflight for any path.
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH", "OPTIONS", "HEAD", "FOO"} {
		for _, p := range []string{"/apps", "/nope", "/sdks/sentry.python/latest", "/aws-lambda-layers", "/sdks//x/y", "/healthz"} {
			reqs = append(reqs, Request{Method: m, Path: p})
		}
	}
	// The redirect names the requested host. Each host gets its own path:
	// the Python server cached redirects by path.
	for i, host := range []string{"example.com", "Example.COM:80", "example.com:8080", "[::1]:9000"} {
		reqs = append(reqs, Request{Method: "GET", Path: fmt.Sprintf("/apps//x/%d", i), Header: map[string]string{"Host": host}})
	}
	// Request headers must not change the response.
	reqs = append(reqs,
		Request{Method: "GET", Path: "/sdks/sentry.python/latest", Header: map[string]string{"If-None-Match": "*"}},
		Request{Method: "GET", Path: "/sdks/sentry.python/latest", Header: map[string]string{"Origin": "https://example.com"}},
		Request{Method: "OPTIONS", Path: "/sdks", Header: map[string]string{
			"Origin": "https://example.com", "Access-Control-Request-Method": "GET",
			"Access-Control-Request-Headers": "sentry-trace"}},
	)
	return reqs
}

func dirNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// jsonFiles lists the version names of the .json files in dir.
func jsonFiles(dir string) []string {
	var names []string
	for _, n := range dirNames(dir) {
		if strings.HasSuffix(n, ".json") {
			names = append(names, strings.TrimSuffix(n, ".json"))
		}
	}
	return names
}

func firstAndLast(s []string, n int) []string {
	if len(s) <= 2*n {
		return s
	}
	return append(s[:n:n], s[len(s)-n:]...)
}

func packageNames(root string) []string {
	var names []string
	for _, reg := range dirNames(filepath.Join(root, "packages")) {
		for _, item := range dirNames(filepath.Join(root, "packages", reg)) {
			if _, err := os.Stat(filepath.Join(root, "packages", reg, item, "__NAMESPACE__")); err == nil {
				for _, sub := range dirNames(filepath.Join(root, "packages", reg, item)) {
					if sub != "__NAMESPACE__" {
						names = append(names, reg+":"+item+"/"+sub)
					}
				}
			} else {
				names = append(names, reg+":"+item)
			}
		}
	}
	return names
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
