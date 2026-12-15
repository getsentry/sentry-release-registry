package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// These tests run against this repository's data, so they also check the
// data itself, and can run against a deployment with E2E_BASE_URL.

var client = &http.Client{
	// Downloads are checked by their redirect, not followed.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func fetch(t *testing.T, path string) *http.Response {
	t.Helper()
	resp, err := client.Get(liveURL + path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func fetchJSON(t *testing.T, path string, v any) {
	t.Helper()
	resp := fetch(t, path)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status %d, want 200", path, resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("GET %s: Content-Type %q", path, ct)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
}

func wantStatus(t *testing.T, path string, status int) *http.Response {
	t.Helper()
	resp := fetch(t, path)
	if resp.StatusCode != status {
		t.Errorf("GET %s: status %d, want %d", path, resp.StatusCode, status)
	}
	return resp
}

type pkg struct {
	Canonical string `json:"canonical"`
	Version   string `json:"version"`
}

func TestHealthz(t *testing.T) {
	resp := wantStatus(t, "/healthz", http.StatusOK)
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "ok\n" {
		t.Errorf("body %q", body)
	}
}

func TestCORS(t *testing.T) {
	for _, path := range []string{"/sdks", "/nope"} {
		resp := fetch(t, path)
		if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "*" {
			t.Errorf("GET %s: Access-Control-Allow-Origin %q", path, got)
		}
		if got := resp.Header.Get("Access-Control-Allow-Headers"); got != "sentry-trace, baggage" {
			t.Errorf("GET %s: Access-Control-Allow-Headers %q", path, got)
		}
	}
}

func TestSDKs(t *testing.T) {
	for _, path := range []string{"/sdks", "/sdks?strict=1"} {
		var sdks map[string]pkg
		fetchJSON(t, path, &sdks)
		if got := sdks["sentry.python"].Canonical; got != "pypi:sentry-sdk" {
			t.Errorf("GET %s: sentry.python is %q", path, got)
		}
		// ":" separates path segments of a canonical name.
		if got := sdks["sentry.java"].Canonical; got != "maven:io.sentry:sentry" {
			t.Errorf("GET %s: sentry.java is %q", path, got)
		}
	}
}

func TestEverySDKResolves(t *testing.T) {
	var sdks map[string]pkg
	fetchJSON(t, "/sdks", &sdks)
	if len(sdks) < 100 {
		t.Fatalf("only %d SDKs", len(sdks))
	}
	for id, latest := range sdks {
		var versions struct {
			Latest   pkg      `json:"latest"`
			Versions []string `json:"versions"`
		}
		fetchJSON(t, "/sdks/"+id+"/versions", &versions)
		if versions.Latest != latest {
			t.Errorf("%s: latest %v, /sdks says %v", id, versions.Latest, latest)
		}
		if !slices.Contains(versions.Versions, latest.Version) {
			t.Errorf("%s: latest version %s is not among its versions", id, latest.Version)
		}
	}
}

func TestSDKLatest(t *testing.T) {
	var p pkg
	fetchJSON(t, "/sdks/sentry.python/latest", &p)
	if p.Canonical != "pypi:sentry-sdk" {
		t.Errorf("canonical %q", p.Canonical)
	}
}

func TestSDKVersionsWithColonCanonical(t *testing.T) {
	var v struct {
		Latest   pkg      `json:"latest"`
		Versions []string `json:"versions"`
	}
	fetchJSON(t, "/sdks/sentry.java/versions", &v)
	if v.Latest.Canonical != "maven:io.sentry:sentry" {
		t.Errorf("canonical %q", v.Latest.Canonical)
	}
	if !slices.Contains(v.Versions, v.Latest.Version) {
		t.Errorf("latest %s not in versions", v.Latest.Version)
	}
}

func TestPackages(t *testing.T) {
	for _, path := range []string{"/packages", "/packages?strict=1"} {
		var pkgs map[string]pkg
		fetchJSON(t, path, &pkgs)
		for _, name := range []string{"pypi:sentry-sdk", "maven:io.sentry:sentry", "npm:@sentry/browser"} {
			if got := pkgs[name].Canonical; got != name {
				t.Errorf("GET %s: %s is %q", path, name, got)
			}
		}
	}
}

func TestPackageVersions(t *testing.T) {
	var v struct {
		Latest   pkg      `json:"latest"`
		Versions []string `json:"versions"`
	}
	fetchJSON(t, "/packages/npm:@sentry/browser/versions", &v)
	if !slices.Contains(v.Versions, v.Latest.Version) || !slices.Contains(v.Versions, "5.0.0") {
		t.Errorf("versions %v, latest %s", v.Versions, v.Latest.Version)
	}
	if i, j := slices.Index(v.Versions, "5.9.0"), slices.Index(v.Versions, "5.10.0"); i < 0 || j < i {
		t.Errorf("versions are not in semver order: 5.9.0 at %d, 5.10.0 at %d", i, j)
	}
}

func TestApps(t *testing.T) {
	var apps map[string]pkg
	fetchJSON(t, "/apps", &apps)
	if apps["sentry-cli"].Canonical != "app:sentry-cli" {
		t.Errorf("sentry-cli: %v", apps["sentry-cli"])
	}
}

func TestDownload(t *testing.T) {
	resp := wantStatus(t, "/apps/sentry-cli/2.0.0?response=download&platform=windows&arch=x86-64&package=sentry-cli", http.StatusFound)
	if got, want := resp.Header.Get("Digest"), "sha256=XH6zBy7cSQHQIJUVWw0bMMADxTsl5KoN0hsx5RDBveI="; got != want {
		t.Errorf("Digest %q, want %q", got, want)
	}
	if got, want := resp.Header.Get("Location"), "https://downloads.sentry-cdn.com/sentry-cli/2.0.0/sentry-cli-Windows-x86_64.exe"; got != want {
		t.Errorf("Location %q, want %q", got, want)
	}
}

func TestDownloadLegacyPackageName(t *testing.T) {
	for _, c := range []struct{ platform, arch, file string }{
		{"Linux", "x86_64", "sentry-linux-x64"},
		{"Linux", "amd64", "sentry-linux-x64"},
		{"Linux", "aarch64", "sentry-linux-arm64"},
		{"linux", "arm64", "sentry-linux-arm64"},
		{"Darwin", "x86_64", "sentry-darwin-x64"},
		{"Darwin", "arm64", "sentry-darwin-arm64"},
		{"Darwin", "universal", "sentry-darwin-x64"},
		{"Windows", "x86_64", "sentry-windows-x64.exe"},
		{"Windows", "aarch64", "sentry-windows-arm64.exe"},
	} {
		resp := wantStatus(t, "/apps/sentry-cli/4.1.0?response=download&platform="+c.platform+"&arch="+c.arch+"&package=sentry-cli", http.StatusFound)
		if got := resp.Header.Get("Digest"); !strings.HasPrefix(got, "sha256=") {
			t.Errorf("%s %s: Digest %q", c.platform, c.arch, got)
		}
		if got, want := resp.Header.Get("Location"), "https://downloads.sentry-cdn.com/sentry-cli/4.1.0/"+c.file; got != want {
			t.Errorf("%s %s: Location %q, want %q", c.platform, c.arch, got, want)
		}
	}
}

func TestDownloadLegacyPackageNameNoBuild(t *testing.T) {
	for _, c := range [][2]string{{"Linux", "i686"}, {"Linux", "armv7"}, {"Windows", "i686"}} {
		wantStatus(t, "/apps/sentry-cli/4.1.0?response=download&platform="+c[0]+"&arch="+c[1]+"&package=sentry-cli", http.StatusNotFound)
	}
}

func TestDownloadLegacyPackageNameKeepsV3Files(t *testing.T) {
	resp := wantStatus(t, "/apps/sentry-cli/3.8.2?response=download&platform=Linux&arch=x86_64&package=sentry-cli", http.StatusFound)
	if got, want := resp.Header.Get("Location"), "https://downloads.sentry-cdn.com/sentry-cli/3.8.2/sentry-cli-Linux-x86_64"; got != want {
		t.Errorf("Location %q, want %q", got, want)
	}
}

func TestMarketingSlugs(t *testing.T) {
	var slugs struct {
		Slugs []string `json:"slugs"`
	}
	fetchJSON(t, "/marketing-slugs", &slugs)
	if !slices.Contains(slugs.Slugs, "browser") || !slices.IsSorted(slugs.Slugs) {
		t.Errorf("slugs %v", slugs.Slugs)
	}
	var flask struct {
		Target struct {
			Package     pkg    `json:"package"`
			Integration string `json:"integration"`
		} `json:"target"`
	}
	fetchJSON(t, "/marketing-slugs/flask", &flask)
	if flask.Target.Package.Canonical != "pypi:sentry-sdk" || flask.Target.Integration != "flask" {
		t.Errorf("flask: %+v", flask.Target)
	}
}

func TestAWSLambdaLayers(t *testing.T) {
	var latest map[string]struct {
		SDKVersion string `json:"sdk_version"`
		Regions    []struct {
			Region  string `json:"region"`
			Version string `json:"version"`
		} `json:"regions"`
	}
	fetchJSON(t, "/aws-lambda-layers", &latest)
	for _, name := range []string{"aws-layer:python", "aws-layer:node"} {
		if l := latest[name]; l.SDKVersion == "" || len(l.Regions) == 0 {
			t.Errorf("%s: %+v", name, l)
		}
	}

	var index map[string]json.RawMessage
	fetchJSON(t, "/aws-lambda-layers/index", &index)
	if _, ok := index["aws-layer:python:v2"]; !ok {
		t.Errorf("index has no aws-layer:python:v2")
	}

	var versions struct {
		Latest   string   `json:"latest"`
		Versions []string `json:"versions"`
	}
	fetchJSON(t, "/aws-lambda-layers/python/versions", &versions)
	if len(versions.Versions) == 0 || versions.Versions[0] != versions.Latest {
		t.Errorf("python versions: latest %s, newest %v", versions.Latest, versions.Versions[:1])
	}

	var layer struct {
		Canonical string `json:"canonical"`
		Runtime   string `json:"runtime"`
		SDKMajor  string `json:"sdk_major"`
		Regions   []struct {
			Version      string `json:"version"`
			LayerVersion string `json:"layer_version"`
		} `json:"regions"`
	}
	fetchJSON(t, "/aws-lambda-layers/python/2.67.0", &layer)
	if layer.Canonical != "aws-layer:python:v2.67.0" || layer.Runtime != "python" || layer.SDKMajor != "2" ||
		len(layer.Regions) == 0 || layer.Regions[0].LayerVersion != layer.Regions[0].Version {
		t.Errorf("python 2.67.0: %+v", layer)
	}
}

func TestNotFound(t *testing.T) {
	for _, path := range []string{
		"/",
		"/apps/sentry-cli/does-not-exist",
		"/sdks/sentry.python/does-not-exist",
		"/sdks/does-not-exist/latest",
		"/packages/npm:does-not-exist/latest",
		"/aws-lambda-layers/python/does-not-exist",
	} {
		wantStatus(t, path, http.StatusNotFound)
	}
}

func TestInvalidPathNotFound(t *testing.T) {
	for _, path := range []string{
		"/apps/sentry-cli%00/latest",
		"/apps/../latest",
		"/packages/:foo/latest",
		"/packages/npm:sentry/../../../etc/latest",
		"/packages/npm:/etc/versions",
	} {
		wantStatus(t, path, http.StatusNotFound)
	}
}
