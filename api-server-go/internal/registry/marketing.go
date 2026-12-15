package registry

import (
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
)

func (r *Registry) marketingSlugs() (map[string]json.RawMessage, error) {
	var slugs map[string]json.RawMessage
	err := readJSON(filepath.Join(r.root, "misc", "marketing-slugs.json"), &slugs)
	if errors.Is(err, ErrNotFound) {
		return nil, errors.New("misc/marketing-slugs.json is missing")
	}
	return slugs, err
}

// MarketingSlugs returns the names of all marketing slugs, sorted.
func (r *Registry) MarketingSlugs() ([]string, error) {
	slugs, err := r.marketingSlugs()
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(slugs)), nil
}

// ResolvedSlug is a marketing slug's definition and the package it points
// to, if that exists.
type ResolvedSlug struct {
	Definition json.RawMessage `json:"definition"`
	Target     any             `json:"target"`
}

type slugTarget struct {
	Package     json.RawMessage `json:"package"`
	Integration string          `json:"integration"`
}

// MarketingSlug resolves a marketing slug. A slug points to an SDK, a
// package, or an integration of an SDK or package.
func (r *Registry) MarketingSlug(slug string) (*ResolvedSlug, error) {
	slugs, err := r.marketingSlugs()
	if err != nil {
		return nil, err
	}
	raw, ok := slugs[slug]
	if !ok || string(raw) == "null" {
		return nil, ErrNotFound
	}
	var def struct {
		Type        string `json:"type"`
		Target      string `json:"target"`
		SDK         string `json:"sdk"`
		Package     string `json:"package"`
		Integration string `json:"integration"`
	}
	if err := json.Unmarshal(raw, &def); err != nil {
		return nil, err
	}

	var pkg json.RawMessage
	switch def.Type {
	case "sdk":
		pkg, err = r.SDK(def.Target, "latest")
	case "package":
		pkg, err = r.Package(def.Target, "latest")
	case "integration":
		switch {
		case def.SDK != "":
			pkg, err = r.SDK(def.SDK, "latest")
		case def.Package != "":
			pkg, err = r.Package(def.Package, "latest")
		}
	}
	if errors.Is(err, ErrNotFound) {
		pkg, err = nil, nil
	}
	if err != nil {
		return nil, err
	}

	res := &ResolvedSlug{Definition: raw}
	switch {
	case pkg == nil:
	case def.Type == "integration":
		res.Target = slugTarget{Package: pkg, Integration: def.Integration}
	default:
		res.Target = pkg
	}
	return res, nil
}
