// Package semver parses and orders semantic versions (https://semver.org).
package semver

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	number          = `0|[1-9][0-9]*`
	prereleaseIdent = `(?:0|[1-9][0-9]*|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*)`
	buildIdent      = `[0-9a-zA-Z-]+`
)

var versionRE = regexp.MustCompile(`^(` + number + `)\.(` + number + `)\.(` + number + `)` +
	`(?:-(` + prereleaseIdent + `(?:\.` + prereleaseIdent + `)*))?` +
	`(?:\+` + buildIdent + `(?:\.` + buildIdent + `)*)?$`)

// Version is a parsed version. Numbers are kept as their digits, so they
// compare correctly at any size.
type Version struct {
	Major, Minor, Patch string
	Prerelease          []string // the dot-separated identifiers, if any
}

// Parse parses a strict semantic version such as "1.2.3-rc.1+build.5".
func Parse(s string) (Version, error) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return Version{}, fmt.Errorf("%q is not a semantic version", s)
	}
	v := Version{Major: m[1], Minor: m[2], Patch: m[3]}
	if m[4] != "" {
		v.Prerelease = strings.Split(m[4], ".")
	}
	return v, nil
}

// Compare orders versions by precedence. Build metadata does not count.
func Compare(a, b Version) int {
	c := cmp.Or(
		compareNumbers(a.Major, b.Major),
		compareNumbers(a.Minor, b.Minor),
		compareNumbers(a.Patch, b.Patch),
	)
	if c != 0 {
		return c
	}
	switch aPre, bPre := len(a.Prerelease) > 0, len(b.Prerelease) > 0; {
	case aPre && !bPre:
		return -1 // a prerelease is older than its release
	case !aPre && bPre:
		return 1
	}
	return slices.CompareFunc(a.Prerelease, b.Prerelease, compareIdentifiers)
}

// Sort sorts version strings from oldest to newest. Versions of the same
// precedence are ordered as strings.
func Sort(versions []string) error {
	parsed := make(map[string]Version, len(versions))
	for _, s := range versions {
		v, err := Parse(s)
		if err != nil {
			return err
		}
		parsed[s] = v
	}
	slices.SortFunc(versions, func(a, b string) int {
		return cmp.Or(Compare(parsed[a], parsed[b]), strings.Compare(a, b))
	})
	return nil
}

// compareNumbers compares strings of digits without leading zeros.
func compareNumbers(a, b string) int {
	return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
}

func isNumber(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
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
