package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

// fixtures are requests to a server for testdata/registry, a small registry
// with every kind of entry and the odd cases among them. The response to
// each has to match testdata/golden/<name>.http, which was recorded from
// the Python server.
var fixtures = []struct {
	name string
	request
}{
	// Listings.
	{"sdks", get("/sdks")},
	{"sdks-strict", get("/sdks?strict=1")},
	{"sdks-strict-false", get("/sdks?strict=0")},
	{"packages", get("/packages")},
	{"packages-strict", get("/packages?strict=TRUE")}, // fails: a package has no latest version
	{"apps", get("/apps")},
	{"marketing-slugs", get("/marketing-slugs")},
	{"aws-lambda-layers", get("/aws-lambda-layers")},
	{"aws-lambda-layers-index", get("/aws-lambda-layers/index")},

	// Packages.
	{"package-latest", get("/packages/npm:@sentry/browser/latest")},
	{"package-version", get("/packages/npm:@sentry/browser/1.2.0")},
	{"package-major", get("/packages/npm:@sentry/browser/1")},
	{"package-prerelease", get("/packages/npm:@sentry/browser/1.1.0-beta.1")},
	{"package-versions", get("/packages/npm:@sentry/browser/versions")},
	{"package-colon-separator", get("/packages/maven:io.sentry:sentry/latest")},
	{"package-slash-separator-versions", get("/packages/maven:io.sentry/sentry/versions")},
	{"package-unicode-and-numbers", get("/packages/pypi:sentry-sdk/latest")},
	{"package-percent-encoded", get("/packages/npm%3A%40sentry%2Fbrowser/latest")},
	{"package-missing-version", get("/packages/npm:@sentry/browser/9.9.9")},
	{"package-missing", get("/packages/npm:@sentry/nope/latest")},
	{"package-missing-versions", get("/packages/npm:@sentry/nope/versions")},
	{"package-namespace", get("/packages/npm:@sentry/latest")},
	{"package-without-colon", get("/packages/sentry-sdk/latest")},
	{"package-without-latest", get("/packages/npm:@sentry/no-latest/versions")},
	{"package-without-latest-version", get("/packages/npm:@sentry/no-latest/0.1.0")},
	{"package-bad-version", get("/packages/npm:bad-version/versions")}, // fails: "1.0" is not semver
	{"package-empty-registry", get("/packages/:browser/latest")},
	{"package-empty-name", get("/packages/npm:/latest")},
	{"package-no-version", get("/packages/npm:@sentry")},
	{"package-trailing-slash", get("/packages/npm:@sentry/browser/latest/")},
	{"package-file-as-folder", get("/packages/npm:@sentry/browser/1.0.0.json/latest")},
	{"package-version-is-nul", get("/packages/npm:@sentry/browser/%00")},

	// Names must not reach files outside their folder.
	{"traversal-package-encoded", get("/packages/npm:@sentry%2F..%2F..%2F..%2Fapps%2Fsentry-cli/latest")},
	{"traversal-package-colons", get("/packages/npm:..:..:apps:sentry-cli/latest")},
	{"traversal-package-version", get("/packages/npm:@sentry/browser/..%2F..%2F..%2F..%2Fapps%2Fsentry-cli%2Flatest")},
	{"traversal-sdk", get("/sdks/..%2Fapps%2Fsentry-cli/latest")},
	{"traversal-sdk-version", get("/sdks/sentry.python/..%2F..%2F..%2F..%2Fapps%2Fsentry-cli%2Flatest")},
	{"traversal-app", get("/apps/..%2Fpackages%2Fpypi%2Fsentry-sdk/latest")},
	{"traversal-app-version", get("/apps/sentry-cli/..%2F..%2Fmisc%2Fmarketing-slugs")},
	{"traversal-dot", get("/apps/%2E/latest")},

	// SDKs.
	{"sdk-latest", get("/sdks/sentry.python/latest")},
	{"sdk-version", get("/sdks/sentry.javascript.browser/1.2.0")},
	{"sdk-versions", get("/sdks/sentry.java/versions")},
	{"sdk-missing-version", get("/sdks/sentry.python/0.0.1")},
	{"sdk-broken-link", get("/sdks/sentry.broken/latest")},
	{"sdk-without-latest", get("/sdks/sentry.no-latest/latest")},
	{"sdk-missing", get("/sdks/sentry.nope/latest")},
	{"sdk-missing-versions", get("/sdks/sentry.nope/versions")},
	{"sdk-nul", get("/sdks/sentry.python%00/latest")},

	// Apps and downloads.
	{"app-version", get("/apps/sentry-cli/2.0.0")},
	{"app-latest", get("/apps/sentry-cli/latest")},
	{"app-missing", get("/apps/nope/latest")},
	{"app-missing-version", get("/apps/sentry-cli/0.0.1")},
	{"download", get("/apps/sentry-cli/2.0.0?response=download&platform=windows&arch=x86-64&package=sentry-cli")},
	{"download-case-insensitive", get("/apps/sentry-cli/2.0.0?response=download&platform=LINUX&arch=X86_64&package=Sentry_CLI")},
	{"download-base64-checksum", get("/apps/sentry-cli/2.0.0?response=download&platform=Linux&arch=aarch64&package=sentry-cli")},
	{"download-without-checksums", get("/apps/sentry-cli/2.0.0?response=download&platform=Darwin&arch=universal&package=sentry-cli")},
	{"download-renamed-package", get("/apps/sentry-cli/4.1.0?response=download&platform=Linux&arch=x86_64&package=sentry-cli")},
	{"download-renamed-universal", get("/apps/sentry-cli/latest?response=download&platform=Darwin&arch=universal&package=sentry-cli")},
	{"download-renamed-windows-arm", get("/apps/sentry-cli/latest?response=download&platform=Windows&arch=aarch64&package=sentry-cli")},
	{"download-new-name", get("/apps/sentry-cli/latest?response=download&platform=linux&arch=arm64&package=sentry")},
	{"download-no-build", get("/apps/sentry-cli/4.1.0?response=download&platform=Linux&arch=i686&package=sentry-cli")},
	{"download-wrong-package", get("/apps/sentry-cli/2.0.0?response=download&platform=Linux&arch=x86_64&package=sentry")},
	{"download-empty-file-list", get("/apps/craft/latest?response=download&platform=Linux&arch=x86_64&package=craft")},
	{"download-missing-parameter", get("/apps/sentry-cli/latest?response=download&platform=Linux&arch=x86_64")},
	{"download-empty-parameters", get("/apps/sentry-cli/latest?response=download&platform=&arch=&package=")},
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
	{"layer-missing-version", get("/aws-lambda-layers/python/9.9.9")},
	{"layer-missing-runtime", get("/aws-lambda-layers/ruby/latest")},

	// Routes, methods and CORS.
	{"healthz", get("/healthz")},
	{"root", get("/")},
	{"unknown", get("/nope")},
	{"trailing-slash", get("/sdks/")},
	{"extra-segment", get("/sdks/sentry.python/latest/extra")},
	{"leading-slashes", get("//sdks/sentry.python/latest")},
	{"repeated-slashes", get("/sdks//sentry.python/latest?x=1")},
	{"repeated-slashes-download", get("/apps//sentry-cli/2.0.0?response=download&platform=windows&arch=x86-64&package=sentry-cli")},
	{"post", request{"POST", "/sdks"}},
	{"post-unknown", request{"POST", "/nope"}},
	{"put-repeated-slashes", request{"PUT", "/sdks//sentry.python/latest"}},
	{"delete", request{"DELETE", "/apps/sentry-cli/latest"}},
	{"options", request{"OPTIONS", "/sdks"}},
	{"options-unknown", request{"OPTIONS", "/nope"}},
	{"head", request{"HEAD", "/sdks/sentry.python/latest"}},
	{"head-missing", request{"HEAD", "/sdks/sentry.nope/latest"}},
}

func TestFixtures(t *testing.T) {
	if *update {
		tg := targetNamed(t, "python")
		for _, f := range fixtures {
			resp, err := fetch(tg.fixture, f.request)
			if err != nil {
				t.Fatalf("%s: %v", f.request, err)
			}
			if err := os.WriteFile(goldenFile(f.name), resp.golden(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return
	}

	eachTarget(t, func(t *testing.T, tg target) {
		if tg.fixture == "" {
			t.Skip("a deployment does not serve testdata/registry")
		}
		for _, f := range fixtures {
			t.Run(f.name, func(t *testing.T) {
				t.Parallel()
				data, err := os.ReadFile(goldenFile(f.name))
				if err != nil {
					t.Fatalf("%v (record it with -update)", err)
				}
				want, err := parseGolden(data)
				if err != nil {
					t.Fatalf("%s: %v", goldenFile(f.name), err)
				}
				got, err := fetch(tg.fixture, f.request)
				if err != nil {
					t.Fatal(err)
				}
				if d := diff(want, got); d != "" {
					t.Errorf("%s\n%s", f.request, d)
				}
			})
		}
	})
}

func goldenFile(name string) string {
	return filepath.Join("testdata", "golden", name+".http")
}
