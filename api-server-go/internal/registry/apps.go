package registry

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// sentry-cli v4 renamed its binaries from sentry-cli-<Platform>-<arch> to
// sentry-<platform>-<arch> and uses Node's arch names. Old install scripts
// still ask for package=sentry-cli with the v3 arch names, so those map onto
// the v4 file names when nothing matches the request as is. v4 has no macOS
// universal build, and its x64 build runs on Apple Silicon through Rosetta.
var (
	legacyPackages = map[string]string{"sentry-cli": "sentry"}
	legacyArches   = map[string]string{
		"x86-64":    "x64",
		"amd64":     "x64",
		"aarch64":   "arm64",
		"universal": "x64",
	}
)

type appFiles struct {
	FileURLs map[string]string `json:"file_urls"`
	Files    map[string]struct {
		URL       string            `json:"url"`
		Checksums map[string]string `json:"checksums"`
	} `json:"files"`
}

// Download is a file of an app.
type Download struct {
	URL string
	// Digest is the file's checksums as a Digest header value, such as
	// "sha256=<base64>", or empty if none are known.
	Digest string
}

// FindDownload finds the file of an app version for a package, platform and
// arch, ignoring case and treating "_" and "-" alike. File names have the
// form <package>-<platform>-<arch>[.exe].
func FindDownload(app json.RawMessage, pkg, arch, platform string) (Download, error) {
	var files appFiles
	if err := json.Unmarshal(app, &files); err != nil {
		return Download{}, err
	}
	url, ok := files.find(pkg, arch, platform)
	if !ok {
		alias, isLegacy := legacyPackages[normalize(pkg)]
		if !isLegacy {
			return Download{}, ErrNotFound
		}
		arch = normalize(arch)
		if a, ok := legacyArches[arch]; ok {
			arch = a
		}
		if url, ok = files.find(alias, arch, platform); !ok {
			return Download{}, ErrNotFound
		}
	}
	digest, err := files.digest(url)
	return Download{URL: url, Digest: digest}, err
}

func normalize(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "_", "-"))
}

func (f appFiles) find(pkg, arch, platform string) (string, bool) {
	wantPackage := normalize(pkg)
	wantArch := normalize(arch)
	wantPlatform := strings.ToLower(platform)
	for _, key := range slices.Sorted(maps.Keys(f.FileURLs)) {
		url := f.FileURLs[key]
		name := strings.ToLower(url[strings.LastIndex(url, "/")+1:])
		parts := strings.Split(strings.TrimSuffix(name, ".exe"), "-")
		n := len(parts)
		if n > 2 &&
			strings.Join(parts[:n-2], "-") == wantPackage &&
			parts[n-2] == wantPlatform &&
			normalize(parts[n-1]) == wantArch {
			return url, true
		}
	}
	return "", false
}

// digest builds a Digest header value from a file's checksums, which are
// listed as "<algo>-hex" or "<algo>-base64".
func (f appFiles) digest(url string) (string, error) {
	for _, key := range slices.Sorted(maps.Keys(f.Files)) {
		file := f.Files[key]
		if file.URL != url {
			continue
		}
		var parts []string
		for _, algo := range slices.Sorted(maps.Keys(file.Checksums)) {
			value := file.Checksums[algo]
			if name, ok := strings.CutSuffix(algo, "-hex"); ok {
				raw, err := hex.DecodeString(value)
				if err != nil {
					return "", fmt.Errorf("checksum %s of %s: %w", algo, url, err)
				}
				parts = append(parts, name+"="+base64.StdEncoding.EncodeToString(raw))
			} else if name, ok := strings.CutSuffix(algo, "-base64"); ok {
				parts = append(parts, name+"="+value)
			}
		}
		return strings.Join(parts, ","), nil
	}
	return "", nil
}
