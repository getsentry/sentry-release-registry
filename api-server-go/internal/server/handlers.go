package server

import (
	"io"
	"net/http"
	"strings"

	"github.com/getsentry/sentry-release-registry/api-server-go/internal/registry"
)

func healthz(w http.ResponseWriter, _ *http.Request) {
	io.WriteString(w, "ok\n")
}

// isStrict reports whether the request asks for a listing to fail if any
// entry does not resolve, rather than leave it out.
func isStrict(r *http.Request) bool {
	switch strings.ToLower(r.URL.Query().Get("strict")) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func writeListing(w http.ResponseWriter, listing func() ([]byte, error)) error {
	body, err := listing()
	if err != nil {
		return err
	}
	return writeJSONBytes(w, body)
}

func (s *server) listSDKs(w http.ResponseWriter, r *http.Request) error {
	if isStrict(r) {
		return writeListing(w, s.sdksStrict)
	}
	return writeListing(w, s.sdks)
}

func (s *server) sdk(w http.ResponseWriter, r *http.Request) error {
	pkg, err := s.registry.SDK(r.PathValue("sdk_id"), r.PathValue("version"))
	if err != nil {
		return err
	}
	return writeJSON(w, pkg)
}

func (s *server) sdkVersions(w http.ResponseWriter, r *http.Request) error {
	versions, err := s.registry.SDKVersions(r.PathValue("sdk_id"))
	if err != nil {
		return err
	}
	return writeJSON(w, versions)
}

func (s *server) listPackages(w http.ResponseWriter, r *http.Request) error {
	if isStrict(r) {
		return writeListing(w, s.packagesStrict)
	}
	return writeListing(w, s.packages)
}

// pkg serves /packages/<name>/<version> and /packages/<name>/versions. The
// name is canonical, such as "npm:@sentry/browser", so it can have slashes.
func (s *server) pkg(w http.ResponseWriter, r *http.Request) error {
	path := r.PathValue("package")
	i := strings.LastIndex(path, "/")
	if i < 0 {
		return registry.ErrNotFound
	}
	name, version := path[:i], path[i+1:]
	if version == "versions" {
		versions, err := s.registry.PackageVersions(name)
		if err != nil {
			return err
		}
		return writeJSON(w, versions)
	}
	pkg, err := s.registry.Package(name, version)
	if err != nil {
		return err
	}
	return writeJSON(w, pkg)
}

func (s *server) listApps(w http.ResponseWriter, _ *http.Request) error {
	return writeListing(w, s.apps)
}

// app serves a version of an app. With ?response=download it redirects to
// the file for the package, platform and arch parameters instead, as
// install scripts use it.
func (s *server) app(w http.ResponseWriter, r *http.Request) error {
	app, err := s.registry.App(r.PathValue("app_id"), r.PathValue("version"))
	if err != nil {
		return err
	}
	query := r.URL.Query()
	if query.Get("response") != "download" {
		return writeJSON(w, app)
	}
	if !query.Has("package") || !query.Has("platform") || !query.Has("arch") {
		return errBadRequest
	}
	download, err := registry.FindDownload(app, query.Get("package"), query.Get("platform"), query.Get("arch"))
	if err != nil {
		return err
	}
	if download.Digest != "" {
		w.Header().Set("Digest", download.Digest)
	}
	http.Redirect(w, r, download.URL, http.StatusFound)
	return nil
}

func (s *server) marketingSlugs(w http.ResponseWriter, _ *http.Request) error {
	slugs, err := s.registry.MarketingSlugs()
	if err != nil {
		return err
	}
	return writeJSON(w, map[string][]string{"slugs": slugs})
}

func (s *server) marketingSlug(w http.ResponseWriter, r *http.Request) error {
	slug, err := s.registry.MarketingSlug(r.PathValue("slug"))
	if err != nil {
		return err
	}
	return writeJSON(w, slug)
}

func (s *server) latestLayers(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, s.layers.Latest)
}

func (s *server) layerIndex(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, s.layers.Index)
}

func (s *server) layerVersions(w http.ResponseWriter, r *http.Request) error {
	versions, ok := s.layers.Versions[r.PathValue("runtime")]
	if !ok {
		return registry.ErrNotFound
	}
	return writeJSON(w, versions)
}

func (s *server) layer(w http.ResponseWriter, r *http.Request) error {
	layer, ok := s.layers.Layer(r.PathValue("runtime"), r.PathValue("version"))
	if !ok {
		return registry.ErrNotFound
	}
	return writeJSON(w, layer)
}
