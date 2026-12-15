package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/getsentry/sentry-release-registry/api-server-go/internal/parity"
)

// fixtureCases run against testdata/registry. Each response must match
// testdata/golden/<name>.http, recorded from the Python server.
var fixtureCases = []struct {
	name string
	req  parity.Request
}{
	// Listings.
	{"sdks", get("/sdks")},
	{"sdks-strict", get("/sdks?strict=1")},
	{"packages", get("/packages")},
	{"packages-strict", get("/packages?strict=true")},
	{"apps", get("/apps")},
	{"marketing-slugs", get("/marketing-slugs")},
	{"aws-lambda-layers", get("/aws-lambda-layers")},
	{"aws-lambda-layers-index", get("/aws-lambda-layers/index")},

	// Packages.
	{"package-latest", get("/packages/npm:@sentry/browser/latest")},
	{"package-prerelease", get("/packages/npm:@sentry/browser/1.1.0-beta.1")},
	{"package-versions", get("/packages/npm:@sentry/browser/versions")},
	{"package-colon-separator", get("/packages/maven:io.sentry:sentry/latest")},
	{"package-slash-separator-versions", get("/packages/maven:io.sentry/sentry/versions")},
	{"package-unicode-and-numbers", get("/packages/pypi:sentry-sdk/latest")},
	{"package-percent-encoded", get("/packages/npm%3A%40sentry%2Fbrowser/latest")},
	{"package-missing-version", get("/packages/npm:@sentry/browser/9.9.9")},
	{"package-missing", get("/packages/npm:@sentry/nope/latest")},
	{"package-without-colon", get("/packages/sentry-sdk/latest")},
	{"package-without-latest", get("/packages/npm:@sentry/no-latest/versions")},
	{"package-dot-segment", get("/packages/npm:@sentry/./browser/latest")},
	{"package-traversal", get("/packages/npm:@sentry/browser/../../../../etc/latest")},
	{"package-empty-segment", get("/packages/npm:@sentry//browser/latest")},
	{"package-empty-registry", get("/packages/:browser/latest")},

	// SDKs.
	{"sdk-latest", get("/sdks/sentry.python/latest")},
	{"sdk-version", get("/sdks/sentry.javascript.browser/1.2.0")},
	{"sdk-versions", get("/sdks/sentry.java/versions")},
	{"sdk-broken-link", get("/sdks/sentry.broken/latest")},
	{"sdk-without-latest", get("/sdks/sentry.no-latest/latest")},
	{"sdk-missing", get("/sdks/sentry.nope/latest")},
	{"sdk-missing-versions", get("/sdks/sentry.nope/versions")},

	// Apps and downloads.
	{"app-version", get("/apps/sentry-cli/2.0.0")},
	{"app-latest", get("/apps/sentry-cli/latest")},
	{"app-missing", get("/apps/nope/latest")},
	{"app-missing-version", get("/apps/sentry-cli/0.0.1")},
	{"download", get("/apps/sentry-cli/2.0.0?response=download&platform=windows&arch=x86-64&package=sentry-cli")},
	{"download-case-insensitive", get("/apps/sentry-cli/2.0.0?response=download&platform=LINUX&arch=X86_64&package=Sentry_CLI")},
	{"download-base64-checksum", get("/apps/sentry-cli/2.0.0?response=download&platform=Linux&arch=aarch64&package=sentry-cli")},
	{"download-without-checksums", get("/apps/sentry-cli/2.0.0?response=download&platform=Darwin&arch=universal&package=sentry-cli")},
	{"download-legacy-name", get("/apps/sentry-cli/4.1.0?response=download&platform=Linux&arch=x86_64&package=sentry-cli")},
	{"download-legacy-universal", get("/apps/sentry-cli/latest?response=download&platform=Darwin&arch=universal&package=sentry-cli")},
	{"download-legacy-windows-arm", get("/apps/sentry-cli/latest?response=download&platform=Windows&arch=aarch64&package=sentry-cli")},
	{"download-new-name", get("/apps/sentry-cli/latest?response=download&platform=linux&arch=arm64&package=sentry")},
	{"download-no-build", get("/apps/sentry-cli/4.1.0?response=download&platform=Linux&arch=i686&package=sentry-cli")},
	{"download-no-files", get("/apps/craft/latest?response=download&platform=Linux&arch=x86_64&package=craft")},
	{"download-missing-parameter", get("/apps/sentry-cli/latest?response=download&platform=Linux&arch=x86_64")},
	{"download-other-response", get("/apps/sentry-cli/latest?response=json&platform=Linux")},
	{"download-missing-app", get("/apps/nope/latest?response=download")},

	// Marketing slugs.
	{"slug-sdk", get("/marketing-slugs/python")},
	{"slug-sdk-namespaced", get("/marketing-slugs/browser")},
	{"slug-package", get("/marketing-slugs/java")},
	{"slug-integration-of-sdk", get("/marketing-slugs/flask")},
	{"slug-integration-of-package", get("/marketing-slugs/spring")},
	{"slug-other-type", get("/marketing-slugs/javascript")},
	{"slug-target-missing", get("/marketing-slugs/gone")},
	{"slug-target-without-latest", get("/marketing-slugs/unresolved")},
	{"slug-not-a-definition", get("/marketing-slugs/createdAt")},
	{"slug-missing", get("/marketing-slugs/nope")},

	// AWS Lambda layers.
	{"layer-versions", get("/aws-lambda-layers/python/versions")},
	{"layer-versions-without-latest", get("/aws-lambda-layers/node/versions")},
	{"layer-latest", get("/aws-lambda-layers/python/latest")},
	{"layer-major", get("/aws-lambda-layers/python/2")},
	{"layer-minor", get("/aws-lambda-layers/python/2.1")},
	{"layer-version", get("/aws-lambda-layers/python/2.0.0")},
	{"layer-prerelease", get("/aws-lambda-layers/python/2.1.0-rc.1")},
	{"layer-without-latest", get("/aws-lambda-layers/node/9.0.0")},
	{"layer-base", get("/aws-lambda-layers/python/base")},
	{"layer-missing-runtime", get("/aws-lambda-layers/ruby/latest")},

	// Routing, methods and CORS.
	{"healthz", get("/healthz")},
	{"root", get("/")},
	{"unknown", get("/nope")},
	{"trailing-slash", get("/sdks/")},
	{"leading-slashes", get("//sdks/sentry.python/latest")},
	{"repeated-slashes-redirect", get("/sdks//sentry.python/latest?x=1")},
	{"repeated-slashes-redirect-host", parity.Request{Method: "GET", Path: "/aws-lambda-layers//python/latest",
		Header: map[string]string{"Host": "Release-Registry.Example.com:80"}}},
	{"post", parity.Request{Method: "POST", Path: "/sdks"}},
	{"post-unknown", parity.Request{Method: "POST", Path: "/nope"}},
	{"put-repeated-slashes", parity.Request{Method: "PUT", Path: "/sdks//sentry.python/latest"}},
	{"options-preflight", parity.Request{Method: "OPTIONS", Path: "/sdks", Header: map[string]string{
		"Origin": "https://example.com", "Access-Control-Request-Method": "GET"}}},
	{"options-unknown", parity.Request{Method: "OPTIONS", Path: "/nope"}},
	{"head", parity.Request{Method: "HEAD", Path: "/sdks/sentry.python/latest"}},
}

func get(path string) parity.Request { return parity.Request{Method: "GET", Path: path} }

func TestFixtures(t *testing.T) {
	if fixtureAddr == "" {
		t.Skip("E2E_BASE_URL is set; fixtures need a server started on testdata/registry")
	}
	for _, c := range fixtureCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, err := parity.Fetch(fixtureAddr, c.req)
			if err != nil {
				t.Fatal(err)
			}
			golden := filepath.Join("testdata", "golden", c.name+".http")
			if *update {
				if err := os.WriteFile(golden, formatGolden(c.req, got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			data, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (record golden files with -update against the Python server)", err)
			}
			want, err := parseGolden(data)
			if err != nil {
				t.Fatalf("%s: %v", golden, err)
			}
			if diff := parity.Diff(want, got); diff != "" {
				t.Errorf("%s %s differs from %s:\n%s", c.req.Method, c.req.Path, golden, diff)
			}
		})
	}
}

// A golden file holds the request line, the status, the headers clients can
// rely on, a blank line and the body. JSON bodies are indented for review;
// they are compared as JSON values.
func formatGolden(req parity.Request, resp *parity.Response) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s %s\n", req.Method, req.Path)
	fmt.Fprintf(&b, "Status: %d\n", resp.Status)
	for _, k := range slices.Sorted(maps.Keys(resp.Header)) {
		if slices.Contains(parity.IgnoredHeaders, k) {
			continue
		}
		fmt.Fprintf(&b, "%s: %s\n", k, resp.Header.Get(k))
	}
	b.WriteString("\n")
	body := resp.Body
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		var indented bytes.Buffer
		if json.Indent(&indented, body, "", "  ") == nil {
			body = indented.Bytes()
		}
	}
	b.Write(body)
	return b.Bytes()
}

func parseGolden(data []byte) (*parity.Response, error) {
	r := textproto.NewReader(bufio.NewReader(bytes.NewReader(data)))
	if _, err := r.ReadLine(); err != nil { // the request
		return nil, err
	}
	header, err := r.ReadMIMEHeader()
	if err != nil {
		return nil, err
	}
	var status int
	if _, err := fmt.Sscan(header.Get("Status"), &status); err != nil {
		return nil, fmt.Errorf("status: %w", err)
	}
	header.Del("Status")
	_, body, _ := bytes.Cut(data, []byte("\n\n"))
	return &parity.Response{Status: status, Header: http.Header(header), Body: body}, nil
}
