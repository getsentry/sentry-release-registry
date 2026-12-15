package e2e

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// TestLive tests servers for the data of this repository, so it tests that
// data too. With E2E_BASE_URL, the server is a deployment.
func TestLive(t *testing.T) {
	eachTarget(t, func(t *testing.T, tg target) {
		for _, test := range []struct {
			name string
			run  func(*testing.T, target)
		}{
			{"Healthz", testHealthz},
			{"CORS", testCORS},
			{"SDKs", testSDKs},
			{"EverySDKHasVersions", testEverySDKHasVersions},
			{"Packages", testPackages},
			{"PackageVersions", testPackageVersions},
			{"Apps", testApps},
			{"Downloads", testDownloads},
			{"MarketingSlugs", testMarketingSlugs},
			{"AWSLambdaLayers", testAWSLambdaLayers},
			{"NotFound", testNotFound},
		} {
			t.Run(test.name, func(t *testing.T) { test.run(t, tg) })
		}
	})
}

// getStatus fetches a path and checks the status of the response.
func getStatus(t *testing.T, tg target, path string, status int) *response {
	t.Helper()
	resp, err := fetch(tg.live, get(path))
	if err != nil {
		t.Fatal(err)
	}
	if resp.status != status {
		t.Fatalf("GET %s: status %d, want %d", path, resp.status, status)
	}
	return resp
}

// getJSON fetches a path and decodes the JSON it has to return into v.
func getJSON(t *testing.T, tg target, path string, v any) {
	t.Helper()
	resp := getStatus(t, tg, path, http.StatusOK)
	if !resp.isJSON {
		t.Fatalf("GET %s: not JSON", path)
	}
	if err := json.Unmarshal(resp.body, v); err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
}

type pkg struct {
	Canonical string `json:"canonical"`
	Version   string `json:"version"`
}

type versions struct {
	Latest   pkg      `json:"latest"`
	Versions []string `json:"versions"`
}

func testHealthz(t *testing.T, tg target) {
	if body := getStatus(t, tg, "/healthz", http.StatusOK).body; string(body) != "ok\n" {
		t.Errorf("body %q", body)
	}
}

func testCORS(t *testing.T, tg target) {
	for path, status := range map[string]int{"/sdks": 200, "/nope": 404} {
		header := getStatus(t, tg, path, status).header
		if got := header.Get("Access-Control-Allow-Origin"); got != "*" {
			t.Errorf("GET %s: Access-Control-Allow-Origin %q", path, got)
		}
		if got := header.Get("Access-Control-Allow-Headers"); got != "sentry-trace, baggage" {
			t.Errorf("GET %s: Access-Control-Allow-Headers %q", path, got)
		}
	}
}

func testSDKs(t *testing.T, tg target) {
	// Strict fails if any SDK does not resolve to a package.
	for _, path := range []string{"/sdks", "/sdks?strict=1"} {
		var sdks map[string]pkg
		getJSON(t, tg, path, &sdks)
		if len(sdks) < 100 {
			t.Errorf("GET %s: only %d SDKs", path, len(sdks))
		}
		if got := sdks["sentry.python"].Canonical; got != "pypi:sentry-sdk" {
			t.Errorf("GET %s: sentry.python is %q", path, got)
		}
		if got := sdks["sentry.java"].Canonical; got != "maven:io.sentry:sentry" {
			t.Errorf("GET %s: sentry.java is %q", path, got)
		}
	}

	var python pkg
	getJSON(t, tg, "/sdks/sentry.python/latest", &python)
	if python.Canonical != "pypi:sentry-sdk" {
		t.Errorf("sentry.python is %q", python.Canonical)
	}
}

func testEverySDKHasVersions(t *testing.T, tg target) {
	var sdks map[string]pkg
	getJSON(t, tg, "/sdks", &sdks)
	for id, latest := range sdks {
		var v versions
		getJSON(t, tg, "/sdks/"+id+"/versions", &v)
		if v.Latest != latest {
			t.Errorf("%s: latest is %v, but %v in /sdks", id, v.Latest, latest)
		}
		if !slices.Contains(v.Versions, latest.Version) {
			t.Errorf("%s: its latest version %s is not among its versions", id, latest.Version)
		}
	}
}

func testPackages(t *testing.T, tg target) {
	// Strict fails if any package has no latest version.
	for _, path := range []string{"/packages", "/packages?strict=1"} {
		var packages map[string]pkg
		getJSON(t, tg, path, &packages)
		for _, name := range []string{"pypi:sentry-sdk", "maven:io.sentry:sentry", "npm:@sentry/browser"} {
			if got := packages[name].Canonical; got != name {
				t.Errorf("GET %s: %s is %q", path, name, got)
			}
		}
	}
}

func testPackageVersions(t *testing.T, tg target) {
	var v versions
	getJSON(t, tg, "/packages/npm:@sentry/browser/versions", &v)
	if !slices.Contains(v.Versions, v.Latest.Version) {
		t.Errorf("latest version %s is not among the versions", v.Latest.Version)
	}
	// In order of version, not of text.
	if i, j := slices.Index(v.Versions, "5.9.0"), slices.Index(v.Versions, "5.10.0"); i < 0 || j < i {
		t.Errorf("5.9.0 is at %d and 5.10.0 at %d", i, j)
	}
}

func testApps(t *testing.T, tg target) {
	var apps map[string]pkg
	getJSON(t, tg, "/apps", &apps)
	if got := apps["sentry-cli"].Canonical; got != "app:sentry-cli" {
		t.Errorf("sentry-cli is %q", got)
	}
}

func testDownloads(t *testing.T, tg target) {
	const cdn = "https://downloads.sentry-cdn.com/sentry-cli/"
	for _, d := range []struct{ version, platform, arch, file string }{
		{"2.0.0", "windows", "x86-64", "sentry-cli-Windows-x86_64.exe"},
		{"3.8.2", "Linux", "x86_64", "sentry-cli-Linux-x86_64"},
		// Version 4 renamed the files. The old names still work.
		{"4.1.0", "Linux", "x86_64", "sentry-linux-x64"},
		{"4.1.0", "Linux", "amd64", "sentry-linux-x64"},
		{"4.1.0", "Linux", "aarch64", "sentry-linux-arm64"},
		{"4.1.0", "linux", "arm64", "sentry-linux-arm64"},
		{"4.1.0", "Darwin", "x86_64", "sentry-darwin-x64"},
		{"4.1.0", "Darwin", "arm64", "sentry-darwin-arm64"},
		{"4.1.0", "Darwin", "universal", "sentry-darwin-x64"},
		{"4.1.0", "Windows", "x86_64", "sentry-windows-x64.exe"},
		{"4.1.0", "Windows", "aarch64", "sentry-windows-arm64.exe"},
		// No such builds.
		{"4.1.0", "Linux", "i686", ""},
		{"4.1.0", "Linux", "armv7", ""},
		{"4.1.0", "Windows", "i686", ""},
	} {
		path := "/apps/sentry-cli/" + d.version + "?response=download&package=sentry-cli&platform=" + d.platform + "&arch=" + d.arch
		if d.file == "" {
			getStatus(t, tg, path, http.StatusNotFound)
			continue
		}
		header := getStatus(t, tg, path, http.StatusFound).header
		if got, want := header.Get("Location"), cdn+d.version+"/"+d.file; got != want {
			t.Errorf("GET %s: Location %q, want %q", path, got, want)
		}
		if got := header.Get("Digest"); !strings.HasPrefix(got, "sha256=") {
			t.Errorf("GET %s: Digest %q", path, got)
		}
	}

	header := getStatus(t, tg, "/apps/sentry-cli/2.0.0?response=download&platform=windows&arch=x86-64&package=sentry-cli", http.StatusFound).header
	if got, want := header.Get("Digest"), "sha256=XH6zBy7cSQHQIJUVWw0bMMADxTsl5KoN0hsx5RDBveI="; got != want {
		t.Errorf("Digest %q, want %q", got, want)
	}
}

func testMarketingSlugs(t *testing.T, tg target) {
	var list struct {
		Slugs []string `json:"slugs"`
	}
	getJSON(t, tg, "/marketing-slugs", &list)
	if !slices.Contains(list.Slugs, "browser") || !slices.IsSorted(list.Slugs) {
		t.Errorf("slugs: %v", list.Slugs)
	}

	var flask struct {
		Target struct {
			Package     pkg    `json:"package"`
			Integration string `json:"integration"`
		} `json:"target"`
	}
	getJSON(t, tg, "/marketing-slugs/flask", &flask)
	if flask.Target.Package.Canonical != "pypi:sentry-sdk" || flask.Target.Integration != "flask" {
		t.Errorf("flask: %+v", flask.Target)
	}
}

func testAWSLambdaLayers(t *testing.T, tg target) {
	type region struct {
		Region       string `json:"region"`
		Version      string `json:"version"`
		LayerVersion string `json:"layer_version"`
	}
	type layer struct {
		Canonical  string   `json:"canonical"`
		Runtime    string   `json:"runtime"`
		SDKVersion string   `json:"sdk_version"`
		SDKMajor   string   `json:"sdk_major"`
		Regions    []region `json:"regions"`
	}

	var latest map[string]layer
	getJSON(t, tg, "/aws-lambda-layers", &latest)
	for _, name := range []string{"aws-layer:python", "aws-layer:node"} {
		if l := latest[name]; l.SDKVersion == "" || len(l.Regions) == 0 {
			t.Errorf("%s: %+v", name, l)
		}
	}

	var index map[string]layer
	getJSON(t, tg, "/aws-lambda-layers/index", &index)
	if l := index["aws-layer:python:v2"]; l.SDKMajor != "2" || l.Runtime != "python" {
		t.Errorf("aws-layer:python:v2: %+v", l)
	}

	var python struct {
		Latest   string   `json:"latest"`
		Versions []string `json:"versions"`
	}
	getJSON(t, tg, "/aws-lambda-layers/python/versions", &python)
	if len(python.Versions) == 0 || python.Versions[0] != python.Latest {
		t.Errorf("python: latest is %s, but the versions start with %.3q", python.Latest, python.Versions)
	}
	if python.Latest != latest["aws-layer:python"].SDKVersion {
		t.Errorf("python: latest is %s, but %s in /aws-lambda-layers", python.Latest, latest["aws-layer:python"].SDKVersion)
	}

	var l layer
	getJSON(t, tg, "/aws-lambda-layers/python/2.67.0", &l)
	if l.Canonical != "aws-layer:python:v2.67.0" || l.Runtime != "python" || l.SDKMajor != "2" ||
		len(l.Regions) == 0 || l.Regions[0].LayerVersion == "" || l.Regions[0].LayerVersion != l.Regions[0].Version {
		t.Errorf("python 2.67.0: %+v", l)
	}
}

func testNotFound(t *testing.T, tg target) {
	for _, path := range []string{
		"/",
		"/apps/sentry-cli/does-not-exist",
		"/sdks/sentry.python/does-not-exist",
		"/sdks/does-not-exist/latest",
		"/packages/npm:does-not-exist/latest",
		"/aws-lambda-layers/python/does-not-exist",
		// Not names of files in the registry.
		"/apps/sentry-cli%00/latest",
		"/apps/..%2Fmisc/marketing-slugs",
		"/packages/:foo/latest",
		"/packages/npm:/etc/versions",
		"/packages/npm:sentry%2F..%2F..%2F..%2Fetc/latest",
	} {
		getStatus(t, tg, path, http.StatusNotFound)
	}
}
