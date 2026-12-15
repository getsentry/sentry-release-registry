package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/getsentry/sentry-release-registry/api-server-go/internal/registry"
)

func handleHealthz(_ *Server, w http.ResponseWriter, _ *http.Request, _ []string) error {
	write(w, http.StatusOK, htmlType, []byte("ok\n"))
	return nil
}

// isStrict reports whether ?strict= asks for listings that fail on any
// unresolvable entry.
func isStrict(r *http.Request) bool {
	switch strings.ToLower(r.URL.Query().Get("strict")) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func handlePackage(s *Server, w http.ResponseWriter, _ *http.Request, p []string) error {
	pkg, err := s.registry.Package(p[0], p[1])
	if err != nil {
		return err
	}
	return writeJSON(w, pkg)
}

type versionsResponse struct {
	Latest   any      `json:"latest"`
	Versions []string `json:"versions"`
}

func handlePackageVersions(s *Server, w http.ResponseWriter, _ *http.Request, p []string) error {
	latest, err := s.registry.Package(p[0], "latest")
	if err != nil {
		return err
	}
	versions, err := s.registry.PackageVersions(p[0])
	if err != nil {
		return err
	}
	return writeJSON(w, versionsResponse{latest, versions})
}

func handlePackages(s *Server, w http.ResponseWriter, r *http.Request, _ []string) error {
	strict, m := isStrict(r), &s.packages
	if strict {
		m = &s.packagesStrict
	}
	pkgs, err := m.get(func() (map[string]json.RawMessage, error) { return s.registry.Packages(strict) })
	if err != nil {
		return err
	}
	return writeJSON(w, pkgs)
}

func handleSDK(s *Server, w http.ResponseWriter, _ *http.Request, p []string) error {
	pkg, err := s.registry.SDK(p[0], p[1])
	if err != nil {
		return err
	}
	return writeJSON(w, pkg)
}

func handleSDKVersions(s *Server, w http.ResponseWriter, _ *http.Request, p []string) error {
	latest, err := s.registry.SDK(p[0], "latest")
	if err != nil {
		return err
	}
	canonical, err := s.registry.SDKCanonical(p[0])
	if err != nil {
		return err
	}
	versions, err := s.registry.PackageVersions(canonical)
	if err != nil {
		return err
	}
	return writeJSON(w, versionsResponse{latest, versions})
}

func handleSDKs(s *Server, w http.ResponseWriter, r *http.Request, _ []string) error {
	strict, m := isStrict(r), &s.sdks
	if strict {
		m = &s.sdksStrict
	}
	sdks, err := m.get(func() (map[string]json.RawMessage, error) { return s.registry.SDKs(strict) })
	if err != nil {
		return err
	}
	return writeJSON(w, sdks)
}

func handleApps(s *Server, w http.ResponseWriter, _ *http.Request, _ []string) error {
	apps, err := s.apps.get(s.registry.Apps)
	if err != nil {
		return err
	}
	return writeJSON(w, apps)
}

// handleApp returns an app version, or with ?response=download redirects to
// the file for the arch, platform and package parameters.
func handleApp(s *Server, w http.ResponseWriter, r *http.Request, p []string) error {
	app, err := s.registry.App(p[0], p[1])
	if err != nil {
		return err
	}
	q := r.URL.Query()
	if q.Get("response") != "download" {
		return writeJSON(w, app)
	}
	if !q.Has("arch") || !q.Has("platform") || !q.Has("package") {
		return errBadRequest
	}
	d, err := registry.FindDownload(app, q.Get("package"), q.Get("arch"), q.Get("platform"))
	if err != nil {
		return err
	}
	if d.Digest != "" {
		w.Header().Set("Digest", d.Digest)
	}
	redirect(w, http.StatusFound, d.URL)
	return nil
}

func handleMarketingSlugs(s *Server, w http.ResponseWriter, _ *http.Request, _ []string) error {
	slugs, err := s.registry.MarketingSlugs()
	if err != nil {
		return err
	}
	return writeJSON(w, map[string][]string{"slugs": slugs})
}

func handleMarketingSlug(s *Server, w http.ResponseWriter, _ *http.Request, p []string) error {
	slug, err := s.registry.MarketingSlug(p[0])
	if err != nil {
		return err
	}
	return writeJSON(w, slug)
}

func handleAWSLayers(s *Server, w http.ResponseWriter, _ *http.Request, _ []string) error {
	return writeJSON(w, s.layers.Latest)
}

func handleAWSLayersIndex(s *Server, w http.ResponseWriter, _ *http.Request, _ []string) error {
	return writeJSON(w, s.layers.Index)
}

func handleAWSLayerVersions(s *Server, w http.ResponseWriter, _ *http.Request, p []string) error {
	index, ok := s.layers.Versions[p[0]]
	if !ok {
		return registry.ErrNotFound
	}
	return writeJSON(w, index)
}

func handleAWSLayer(s *Server, w http.ResponseWriter, _ *http.Request, p []string) error {
	layer, ok := s.layers.Layer(p[0], p[1])
	if !ok {
		return registry.ErrNotFound
	}
	return writeJSON(w, layer)
}
