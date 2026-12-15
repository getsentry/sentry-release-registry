package registry

import (
	"cmp"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// App returns a version of an app, or the version "latest".
func (r *Registry) App(id, version string) (json.RawMessage, error) {
	var app json.RawMessage
	if err := r.readJSON("apps/"+id+"/"+version+".json", &app); err != nil {
		return nil, err
	}
	return app, nil
}

// Apps returns the latest version of every app, keyed by app name.
func (r *Registry) Apps() (map[string]json.RawMessage, error) {
	ids, err := r.readDir("apps")
	if err != nil {
		return nil, err
	}
	apps := make(map[string]json.RawMessage, len(ids))
	for _, id := range ids {
		app, err := r.App(id, "latest")
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("app %s: %w", id, err)
		}
		apps[id] = app
	}
	return apps, nil
}

// Download is a file of an app version.
type Download struct {
	URL string
	// Digest is the file's checksums as the value of a Digest header, such
	// as "sha256=<base64>". It is empty if no checksums are known.
	Digest string
}

// sentry-cli 4 renamed its files from sentry-cli-<Platform>-<arch> to
// sentry-<platform>-<arch>, with Node's names for the arch. Install scripts
// written for older versions still ask for the package "sentry-cli" with
// the old arch names, so when nothing matches, those are translated.
//
// Version 4 has no universal macOS build; its x64 build runs on Apple
// silicon through Rosetta.
var (
	renamedPackages = map[string]string{"sentry-cli": "sentry"}
	renamedArches   = map[string]string{
		"x86-64":    "x64",
		"amd64":     "x64",
		"aarch64":   "arm64",
		"universal": "x64",
	}
)

// FindDownload returns the file of an app version, as returned by
// [Registry.App], that was built for a package, platform and arch.
//
// Files are named <package>-<platform>-<arch>, with ".exe" on Windows.
// Case does not matter, and "_" and "-" are the same.
func FindDownload(app json.RawMessage, pkg, platform, arch string) (*Download, error) {
	var files struct {
		URLs  map[string]string `json:"file_urls"`
		Files map[string]struct {
			URL       string            `json:"url"`
			Checksums map[string]string `json:"checksums"`
		} `json:"files"`
	}
	if err := json.Unmarshal(app, &files); err != nil {
		return nil, err
	}

	pkg, platform, arch = normalize(pkg), strings.ToLower(platform), normalize(arch)
	find := func(pkg, arch string) (string, bool) {
		// Sorted, so that the same file wins if several match.
		for _, name := range slices.Sorted(maps.Keys(files.URLs)) {
			url := files.URLs[name]
			file := strings.ToLower(url[strings.LastIndex(url, "/")+1:])
			parts := strings.Split(strings.TrimSuffix(file, ".exe"), "-")
			if n := len(parts); n > 2 &&
				strings.Join(parts[:n-2], "-") == pkg &&
				parts[n-2] == platform &&
				normalize(parts[n-1]) == arch {
				return url, true
			}
		}
		return "", false
	}

	url, ok := find(pkg, arch)
	if renamed, isRenamed := renamedPackages[pkg]; !ok && isRenamed {
		url, ok = find(renamed, cmp.Or(renamedArches[arch], arch))
	}
	if !ok {
		return nil, ErrNotFound
	}

	for _, name := range slices.Sorted(maps.Keys(files.Files)) {
		if file := files.Files[name]; file.URL == url {
			digest, err := digestHeader(file.Checksums)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", url, err)
			}
			return &Download{URL: url, Digest: digest}, nil
		}
	}
	return &Download{URL: url}, nil
}

func normalize(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "_", "-"))
}

// digestHeader formats checksums, which are keyed "<algorithm>-hex" or
// "<algorithm>-base64", as "<algorithm>=<base64>,...".
func digestHeader(checksums map[string]string) (string, error) {
	var digests []string
	for _, key := range slices.Sorted(maps.Keys(checksums)) {
		value := checksums[key]
		if algorithm, ok := strings.CutSuffix(key, "-hex"); ok {
			sum, err := hex.DecodeString(value)
			if err != nil {
				return "", fmt.Errorf("checksum %s: %w", key, err)
			}
			digests = append(digests, algorithm+"="+base64.StdEncoding.EncodeToString(sum))
		} else if algorithm, ok := strings.CutSuffix(key, "-base64"); ok {
			digests = append(digests, algorithm+"="+value)
		}
	}
	return strings.Join(digests, ","), nil
}
