// Package semver parses and orders semantic versions (https://semver.org).
package semver

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"
)

const (
	num        = `0|[1-9][0-9]*`
	preIdent   = `(?:0|[1-9][0-9]*|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*)`
	buildIdent = `[0-9a-zA-Z-]+`
)

var versionRE = regexp.MustCompile(`^(` + num + `)\.(` + num + `)\.(` + num + `)` +
	`(?:-(` + preIdent + `(?:\.` + preIdent + `)*))?` +
	`(?:\+(` + buildIdent + `(?:\.` + buildIdent + `)*))?$`)

// Version is a parsed version. Numbers are kept as strings, without leading
// zeros, so that they compare correctly at any size.
type Version struct {
	Major, Minor, Patch string
	Prerelease, Build   string
}

// Parse parses a strict semver string such as "1.2.3-rc.1+build.5".
func Parse(s string) (Version, error) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return Version{}, fmt.Errorf("%q is not a valid semantic version", s)
	}
	return Version{Major: m[1], Minor: m[2], Patch: m[3], Prerelease: m[4], Build: m[5]}, nil
}

// Compare returns -1, 0 or +1 by precedence. Build metadata is ignored.
func Compare(a, b Version) int {
	if c := compareNumbers(a.Major, b.Major); c != 0 {
		return c
	}
	if c := compareNumbers(a.Minor, b.Minor); c != 0 {
		return c
	}
	if c := compareNumbers(a.Patch, b.Patch); c != 0 {
		return c
	}
	switch {
	case a.Prerelease == b.Prerelease:
		return 0
	case a.Prerelease == "":
		return 1 // a release is newer than its prereleases
	case b.Prerelease == "":
		return -1
	}
	as, bs := strings.Split(a.Prerelease, "."), strings.Split(b.Prerelease, ".")
	for i := range min(len(as), len(bs)) {
		if c := compareIdentifiers(as[i], bs[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(as), len(bs))
}

// compareNumbers compares decimal strings without leading zeros.
func compareNumbers(a, b string) int {
	return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
}

func isNumber(s string) bool {
	return strings.Trim(s, "0123456789") == ""
}

// compareIdentifiers orders prerelease identifiers: numbers by value and
// before words, words alphabetically.
func compareIdentifiers(a, b string) int {
	an, bn := isNumber(a), isNumber(b)
	switch {
	case an && bn:
		return compareNumbers(a, b)
	case an:
		return -1
	case bn:
		return 1
	}
	return strings.Compare(a, b)
}
