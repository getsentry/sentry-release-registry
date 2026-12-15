// Package registry reads release data from a checkout of this repository:
// packages, SDKs, apps, marketing slugs and AWS Lambda layers.
package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/getsentry/sentry-release-registry/api-server-go/internal/semver"
)

// ErrNotFound is returned for anything that does not exist, including names
// that are not valid paths.
var ErrNotFound = errors.New("not found")

// namespaceMarker marks a folder such as packages/npm/@sentry whose
// subfolders are packages.
const namespaceMarker = "__NAMESPACE__"

// Registry is a checkout of this repository.
type Registry struct {
	root   string
	report func(error)
}

// New returns a registry rooted at root. report receives problems that are
// skipped rather than failing a request, such as an SDK whose link is broken.
func New(root string, report func(error)) *Registry {
	if report == nil {
		report = func(error) {}
	}
	return &Registry{root: root, report: report}
}

// path joins path components under the root. Components may contain "/" but
// no empty, "." or ".." segment, so a request can never leave the root.
func (r *Registry) path(components ...string) (string, error) {
	elems := []string{r.root}
	for _, c := range components {
		for _, seg := range strings.Split(c, "/") {
			if seg == "" || seg == "." || seg == ".." || strings.ContainsRune(seg, 0) {
				return "", ErrNotFound
			}
		}
		elems = append(elems, c)
	}
	return filepath.Join(elems...), nil
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func listDir(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, nil
}

// packageDir maps a canonical name such as "maven:io.sentry:sentry" to its
// folder below packages/, here "maven/io.sentry/sentry".
func packageDir(canonical string) (string, error) {
	registry, name, ok := strings.Cut(canonical, ":")
	if !ok {
		return "", ErrNotFound
	}
	return registry + "/" + strings.ReplaceAll(name, ":", "/"), nil
}

// Package returns a version of a package, or "latest".
func (r *Registry) Package(canonical, version string) (json.RawMessage, error) {
	dir, err := packageDir(canonical)
	if err != nil {
		return nil, err
	}
	p, err := r.path("packages", dir, version+".json")
	if err != nil {
		return nil, err
	}
	var data json.RawMessage
	return data, readJSON(p, &data)
}

// PackageVersions returns all versions of a package, oldest first.
func (r *Registry) PackageVersions(canonical string) ([]string, error) {
	dir, err := packageDir(canonical)
	if err != nil {
		return nil, err
	}
	p, err := r.path("packages", dir)
	if err != nil {
		return nil, err
	}
	names, err := listDir(p)
	if err != nil {
		return nil, err
	}
	type entry struct {
		name string
		v    semver.Version
	}
	var versions []entry
	for _, name := range names {
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		var pkg struct {
			Version string `json:"version"`
		}
		if err := readJSON(filepath.Join(p, name), &pkg); err != nil {
			return nil, fmt.Errorf("%s/%s: %w", dir, name, err)
		}
		if slices.ContainsFunc(versions, func(e entry) bool { return e.name == pkg.Version }) {
			continue // latest.json and the like repeat a version
		}
		v, err := semver.Parse(pkg.Version)
		if err != nil {
			return nil, fmt.Errorf("%s/%s: %w", dir, name, err)
		}
		versions = append(versions, entry{pkg.Version, v})
	}
	slices.SortFunc(versions, func(a, b entry) int {
		if c := semver.Compare(a.v, b.v); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})
	out := make([]string, len(versions))
	for i, e := range versions {
		out[i] = e.name
	}
	return out, nil
}

// packageNames lists the canonical names of all package folders, such as
// "npm:@sentry/browser".
func (r *Registry) packageNames() ([]string, error) {
	root := filepath.Join(r.root, "packages")
	registries, err := listDir(root)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, reg := range registries {
		items, err := listDir(filepath.Join(root, reg))
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if _, err := os.Stat(filepath.Join(root, reg, item, namespaceMarker)); err != nil {
				names = append(names, reg+":"+item)
				continue
			}
			subitems, err := listDir(filepath.Join(root, reg, item))
			if err != nil {
				return nil, err
			}
			for _, sub := range subitems {
				if sub != namespaceMarker {
					names = append(names, reg+":"+item+"/"+sub)
				}
			}
		}
	}
	return names, nil
}

// Packages returns the latest version of every package by canonical name.
// Packages without a latest version are left out, or with strict an error.
func (r *Registry) Packages(strict bool) (map[string]json.RawMessage, error) {
	names, err := r.packageNames()
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	for _, name := range names {
		data, err := r.Package(name, "latest")
		if errors.Is(err, ErrNotFound) {
			if strict {
				return nil, fmt.Errorf("package %s has no latest version", name)
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("package %s: %w", name, err)
		}
		var pkg struct {
			Canonical string `json:"canonical"`
		}
		if err := json.Unmarshal(data, &pkg); err != nil {
			return nil, fmt.Errorf("package %s: %w", name, err)
		}
		out[pkg.Canonical] = data
	}
	return out, nil
}

// sdkLink returns the canonical name of the package an SDK links to.
func (r *Registry) sdkLink(id string) (string, error) {
	p, err := r.path("sdks", id, "latest.json")
	if err != nil {
		return "", err
	}
	var sdk struct {
		Canonical string `json:"canonical"`
	}
	return sdk.Canonical, readJSON(p, &sdk)
}

// SDK returns a version of the package an SDK links to, or "latest".
func (r *Registry) SDK(id, version string) (json.RawMessage, error) {
	canonical, err := r.sdkLink(id)
	if err != nil {
		return nil, err
	}
	return r.Package(canonical, version)
}

// SDKCanonical returns the canonical name of an SDK's latest package.
func (r *Registry) SDKCanonical(id string) (string, error) {
	data, err := r.SDK(id, "latest")
	if err != nil {
		return "", err
	}
	var pkg struct {
		Canonical string `json:"canonical"`
	}
	return pkg.Canonical, json.Unmarshal(data, &pkg)
}

// SDKs returns the latest package of every SDK by SDK name. An SDK without
// sdks/<id>/latest.json, such as a broken link, is reported and left out. An SDK whose package has no latest version is
// left out, or with strict an error.
func (r *Registry) SDKs(strict bool) (map[string]json.RawMessage, error) {
	ids, err := listDir(filepath.Join(r.root, "sdks"))
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	for _, id := range ids {
		canonical, err := r.sdkLink(id)
		if errors.Is(err, ErrNotFound) {
			r.report(fmt.Errorf("sdks/%s/latest.json does not exist", id))
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("sdk %s: %w", id, err)
		}
		data, err := r.Package(canonical, "latest")
		if errors.Is(err, ErrNotFound) {
			if strict {
				return nil, fmt.Errorf("sdk %s: package %s has no latest version", id, canonical)
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("sdk %s: %w", id, err)
		}
		out[id] = data
	}
	return out, nil
}

// App returns a version of an app, or "latest".
func (r *Registry) App(id, version string) (json.RawMessage, error) {
	p, err := r.path("apps", id, version+".json")
	if err != nil {
		return nil, err
	}
	var data json.RawMessage
	return data, readJSON(p, &data)
}

// Apps returns the latest version of every app. Apps without a latest
// version are reported and left out.
func (r *Registry) Apps() (map[string]json.RawMessage, error) {
	ids, err := listDir(filepath.Join(r.root, "apps"))
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	for _, id := range ids {
		data, err := r.App(id, "latest")
		if errors.Is(err, ErrNotFound) {
			r.report(fmt.Errorf("app %s has no latest version", id))
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("app %s: %w", id, err)
		}
		out[id] = data
	}
	return out, nil
}
