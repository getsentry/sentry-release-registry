// Package registry reads release data from this repository's tree:
// packages, SDKs, apps, marketing slugs and AWS Lambda layers.
package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"syscall"

	"github.com/getsentry/sentry-release-registry/api-server-go/internal/semver"
)

// ErrNotFound means that what was asked for is not in the registry.
var ErrNotFound = errors.New("not found")

// namespaceMarker is a file that marks a folder such as packages/npm/@sentry
// as a namespace: its subfolders are the packages.
const namespaceMarker = "__NAMESPACE__"

// Registry reads the tree of this repository.
type Registry struct {
	fsys fs.FS
}

// New returns a registry that reads from fsys, the root of this repository.
//
// Names from requests become file names, so fsys has to keep them inside
// the tree: use [os.Root.FS], which also refuses symlinks that leave it.
func New(fsys fs.FS) *Registry {
	return &Registry{fsys: fsys}
}

// readJSON decodes the file name into v. A name that is not a file in the
// tree gives ErrNotFound.
//
// Callers build name by joining with "/" rather than with [path.Join], which
// would resolve ".." elements instead of leaving them to be rejected.
func (r *Registry) readJSON(name string, v any) error {
	data, err := fs.ReadFile(r.fsys, name)
	if err != nil {
		if isNotFound(err) {
			return ErrNotFound
		}
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// isNotFound reports whether err says that a name does not name a file:
// nothing is there, part of it is a file rather than a folder, or it is not
// a valid path at all (an empty, "." or ".." element, a NUL byte, too long).
func isNotFound(err error) bool {
	return errors.Is(err, fs.ErrNotExist) ||
		errors.Is(err, fs.ErrInvalid) ||
		errors.Is(err, syscall.ENOTDIR) ||
		errors.Is(err, syscall.EINVAL) ||
		errors.Is(err, syscall.ENAMETOOLONG)
}

func (r *Registry) readDir(name string) ([]string, error) {
	entries, err := fs.ReadDir(r.fsys, name)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, nil
}

// canonical is the part of a package's JSON that names it.
type canonical struct {
	Canonical string `json:"canonical"`
}

// packageDir returns the folder of a package from its canonical name, such
// as "npm:@sentry/browser". Further colons separate folders too:
// "maven:io.sentry:sentry" is packages/maven/io.sentry/sentry.
func packageDir(canonical string) (string, error) {
	registry, name, ok := strings.Cut(canonical, ":")
	if !ok {
		return "", ErrNotFound
	}
	return "packages/" + registry + "/" + strings.ReplaceAll(name, ":", "/"), nil
}

// Package returns a version of a package. The version "latest" and partial
// versions such as "8" or "8.1" are links to full versions.
func (r *Registry) Package(canonical, version string) (json.RawMessage, error) {
	dir, err := packageDir(canonical)
	if err != nil {
		return nil, err
	}
	var pkg json.RawMessage
	if err := r.readJSON(dir+"/"+version+".json", &pkg); err != nil {
		return nil, err
	}
	return pkg, nil
}

// Versions is the latest version of a package and the names of all its
// versions, oldest first.
type Versions struct {
	Latest   json.RawMessage `json:"latest"`
	Versions []string        `json:"versions"`
}

// PackageVersions returns the versions of a package.
func (r *Registry) PackageVersions(canonical string) (*Versions, error) {
	latest, err := r.Package(canonical, "latest")
	if err != nil {
		return nil, err
	}
	dir, _ := packageDir(canonical)
	files, err := r.readDir(dir)
	if err != nil {
		return nil, err
	}
	// Several files can hold the same version: latest.json, 8.json and
	// 8.1.json all link to a full version.
	seen := map[string]bool{}
	for _, file := range files {
		if !strings.HasSuffix(file, ".json") {
			continue
		}
		var pkg struct {
			Version string `json:"version"`
		}
		if err := r.readJSON(dir+"/"+file, &pkg); err != nil {
			// %v: a broken link here is bad data, not a missing package.
			return nil, fmt.Errorf("%s/%s: %v", dir, file, err)
		}
		seen[pkg.Version] = true
	}
	versions := slices.Collect(maps.Keys(seen))
	if err := semver.Sort(versions); err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	return &Versions{Latest: latest, Versions: versions}, nil
}

// packageNames lists every package as "<registry>:<name>".
func (r *Registry) packageNames() ([]string, error) {
	registries, err := r.readDir("packages")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, registry := range registries {
		dir := "packages/" + registry
		items, err := r.readDir(dir)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if _, err := fs.Stat(r.fsys, dir+"/"+item+"/"+namespaceMarker); err != nil {
				names = append(names, registry+":"+item)
				continue
			}
			packages, err := r.readDir(dir + "/" + item)
			if err != nil {
				return nil, err
			}
			for _, pkg := range packages {
				if pkg != namespaceMarker {
					names = append(names, registry+":"+item+"/"+pkg)
				}
			}
		}
	}
	return names, nil
}

// Packages returns the latest version of every package, keyed by canonical
// name. A package without a latest version is left out, or is an error if
// strict is set.
func (r *Registry) Packages(strict bool) (map[string]json.RawMessage, error) {
	names, err := r.packageNames()
	if err != nil {
		return nil, err
	}
	packages := make(map[string]json.RawMessage, len(names))
	for _, name := range names {
		pkg, err := r.Package(name, "latest")
		if errors.Is(err, ErrNotFound) {
			if strict {
				return nil, fmt.Errorf("package %s has no latest version", name)
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("package %s: %w", name, err)
		}
		var c canonical
		if err := json.Unmarshal(pkg, &c); err != nil {
			return nil, fmt.Errorf("package %s: %w", name, err)
		}
		packages[c.Canonical] = pkg
	}
	return packages, nil
}

// sdkPackage returns the canonical name of the package an SDK stands for.
// sdks/<id> is a link to the package's folder.
func (r *Registry) sdkPackage(id string) (string, error) {
	var c canonical
	if err := r.readJSON("sdks/"+id+"/latest.json", &c); err != nil {
		return "", err
	}
	return c.Canonical, nil
}

// SDK returns a version of the package an SDK stands for.
func (r *Registry) SDK(id, version string) (json.RawMessage, error) {
	pkg, err := r.sdkPackage(id)
	if err != nil {
		return nil, err
	}
	return r.Package(pkg, version)
}

// SDKVersions returns the versions of the package an SDK stands for.
func (r *Registry) SDKVersions(id string) (*Versions, error) {
	pkg, err := r.sdkPackage(id)
	if err != nil {
		return nil, err
	}
	return r.PackageVersions(pkg)
}

// SDKs returns the latest package version of every SDK, keyed by SDK name.
//
// An SDK whose link is broken is logged as an error and left out. An SDK
// whose package has no latest version is left out too, or is an error if
// strict is set.
func (r *Registry) SDKs(strict bool) (map[string]json.RawMessage, error) {
	ids, err := r.readDir("sdks")
	if err != nil {
		return nil, err
	}
	sdks := make(map[string]json.RawMessage, len(ids))
	for _, id := range ids {
		name, err := r.sdkPackage(id)
		if errors.Is(err, ErrNotFound) {
			slog.Error("SDK does not link to a package", "sdk", id)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("sdk %s: %w", id, err)
		}
		pkg, err := r.Package(name, "latest")
		if errors.Is(err, ErrNotFound) {
			if strict {
				return nil, fmt.Errorf("sdk %s: package %s has no latest version", id, name)
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("sdk %s: %w", id, err)
		}
		sdks[id] = pkg
	}
	return sdks, nil
}
