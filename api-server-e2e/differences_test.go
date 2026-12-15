package e2e

import (
	"strings"
	"testing"
)

// differences are the requests that the Go server answers differently from
// the Python server on purpose. Both statuses are tested, so that this list
// stays true for as long as there is a Python server.
var differences = []struct {
	name string
	request
	python, golang int
}{
	// The Python server crashed on these.
	{"download from an app version that lists no files",
		get("/apps/craft/0.9.0?response=download&platform=Linux&arch=x86_64&package=craft"), 500, 404},
	{"marketing slug that is not a definition",
		get("/marketing-slugs/createdAt"), 500, 404},
	{"name that is too long for a file",
		get("/sdks/" + strings.Repeat("a", 300) + "/latest"), 500, 404},

	// The Go server answers a path that is not in its simplest form with a
	// redirect to the one that is. The Python server did so only for
	// repeated slashes outside of package names.
	{"repeated slashes in a package name",
		get("/packages/npm:@sentry//browser/latest"), 404, 200},
	{"dot segment",
		get("/packages/npm:@sentry/./browser/latest"), 404, 200},
	{"dot-dot segment",
		get("/sdks/sentry.python/../sentry.java/latest"), 404, 200},
}

func TestDifferences(t *testing.T) {
	eachTarget(t, func(t *testing.T, tg target) {
		if tg.fixture == "" {
			t.Skip("a deployment does not serve testdata/registry")
		}
		for _, d := range differences {
			t.Run(d.name, func(t *testing.T) {
				want := d.golang
				if tg.name == "python" {
					want = d.python
				}
				got, err := fetch(tg.fixture, d.request)
				if err != nil {
					t.Fatal(err)
				}
				if got.status != want {
					t.Errorf("%s: status %d, want %d", d.request, got.status, want)
				}
			})
		}
	})
}
