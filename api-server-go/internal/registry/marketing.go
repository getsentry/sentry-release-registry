package registry

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
)

// marketingSlugs reads the slugs: short names for SDKs, packages and
// integrations, as the docs use them.
func (r *Registry) marketingSlugs() (map[string]json.RawMessage, error) {
	var slugs map[string]json.RawMessage
	if err := r.readJSON("misc/marketing-slugs.json", &slugs); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, errors.New("misc/marketing-slugs.json is missing")
		}
		return nil, err
	}
	return slugs, nil
}

// MarketingSlugs returns all marketing slugs, sorted.
func (r *Registry) MarketingSlugs() ([]string, error) {
	slugs, err := r.marketingSlugs()
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(slugs)), nil
}

// MarketingSlug is a slug's definition and what it resolves to.
type MarketingSlug struct {
	Definition json.RawMessage `json:"definition"`
	// Target is the latest version of the package the slug points to, an
	// IntegrationTarget, or nil if the slug does not resolve.
	Target any `json:"target"`
}

// IntegrationTarget is the target of a slug for an integration.
type IntegrationTarget struct {
	Package     json.RawMessage `json:"package"`
	Integration json.RawMessage `json:"integration"`
}

// MarketingSlug resolves a marketing slug.
func (r *Registry) MarketingSlug(slug string) (*MarketingSlug, error) {
	slugs, err := r.marketingSlugs()
	if err != nil {
		return nil, err
	}
	var def struct {
		Type        string          `json:"type"`
		Target      string          `json:"target"`
		SDK         string          `json:"sdk"`
		Package     string          `json:"package"`
		Integration json.RawMessage `json:"integration"`
	}
	// The file also has entries that are not definitions, such as
	// "createdAt". Those do not decode, or have no type.
	raw, ok := slugs[slug]
	if !ok || json.Unmarshal(raw, &def) != nil || def.Type == "" {
		return nil, ErrNotFound
	}

	var pkg json.RawMessage
	switch {
	case def.Type == "sdk":
		pkg, err = r.SDK(def.Target, "latest")
	case def.Type == "package":
		pkg, err = r.Package(def.Target, "latest")
	case def.Type == "integration" && def.SDK != "":
		pkg, err = r.SDK(def.SDK, "latest")
	case def.Type == "integration" && def.Package != "":
		pkg, err = r.Package(def.Package, "latest")
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}

	resolved := &MarketingSlug{Definition: raw}
	switch {
	case pkg == nil:
	case def.Type == "integration":
		resolved.Target = IntegrationTarget{Package: pkg, Integration: def.Integration}
	default:
		resolved.Target = pkg
	}
	return resolved, nil
}
