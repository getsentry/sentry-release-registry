package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/getsentry/sentry-release-registry/api-server-go/internal/semver"
)

// Layer is an AWS Lambda layer for one SDK version: the fields of its file
// plus "runtime", "sdk_major", a "canonical" name that includes the version,
// and "layer_version" in every region.
type Layer map[string]any

// LayerVersions lists the SDK versions that have a layer for a runtime.
type LayerVersions struct {
	Runtime  string   `json:"runtime"`
	Latest   string   `json:"latest"`
	Versions []string `json:"versions"` // newest first
	// Metadata has the "sdk_version" of each version, and its
	// "compatible_runtimes" and "compatible_architectures" if it lists any.
	Metadata map[string]map[string]any `json:"version_metadata"`
}

// AWSLambdaLayers is everything in aws-lambda-layers/<runtime>/. Each
// runtime has a file per SDK version, and links to them for the latest
// version ("latest"), for each major ("2") and for each minor ("2.1").
type AWSLambdaLayers struct {
	// Latest is the latest layer of each runtime, keyed by canonical name,
	// with the fields of its file only.
	Latest map[string]Layer
	// Index is the latest layer of each runtime and of each of its majors,
	// keyed by canonical name, such as "aws-layer:python:v2".
	Index map[string]Layer
	// Versions is the version list of each runtime.
	Versions map[string]*LayerVersions

	layers map[layerKey]Layer
}

type layerKey struct{ runtime, version string }

// Layer returns the layer of a runtime for an SDK version, which can be
// "latest", a major, a minor or a full version.
func (l *AWSLambdaLayers) Layer(runtime, version string) (Layer, bool) {
	layer, ok := l.layers[layerKey{runtime, version}]
	return layer, ok
}

// AWSLambdaLayers reads all layers. They are few and are asked for
// together, so they are read once rather than on every request.
func (r *Registry) AWSLambdaLayers() (*AWSLambdaLayers, error) {
	layers := &AWSLambdaLayers{
		Latest:   map[string]Layer{},
		Index:    map[string]Layer{},
		Versions: map[string]*LayerVersions{},
		layers:   map[layerKey]Layer{},
	}
	runtimes, err := r.readDir("aws-lambda-layers")
	if err != nil {
		return nil, err
	}
	for _, runtime := range runtimes {
		if err := r.readRuntime(layers, runtime); err != nil {
			return nil, fmt.Errorf("aws-lambda-layers/%s: %w", runtime, err)
		}
	}
	return layers, nil
}

func (r *Registry) readRuntime(layers *AWSLambdaLayers, runtime string) error {
	dir := "aws-lambda-layers/" + runtime
	files, err := r.readDir(dir)
	if err != nil {
		return err
	}
	versions := &LayerVersions{Runtime: runtime, Versions: []string{}, Metadata: map[string]map[string]any{}}
	var latest Layer
	var majors []Layer

	for _, file := range files {
		version, ok := strings.CutSuffix(file, ".json")
		if !ok || version == "base" { // base.json is the template for new layers
			continue
		}
		fields, err := r.readLayer(dir + "/" + file)
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		layer, err := newLayer(fields, runtime, version)
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		layers.layers[layerKey{runtime, version}] = layer

		switch _, err := semver.Parse(version); {
		case version == "latest":
			latest = layer
			layers.Latest[fields["canonical"].(string)] = fields
		case isDigits(version):
			majors = append(majors, layer)
		case err == nil:
			versions.Versions = append(versions.Versions, version)
			metadata := map[string]any{"sdk_version": fields["sdk_version"]}
			for _, key := range []string{"compatible_runtimes", "compatible_architectures"} {
				if list, _ := fields[key].([]any); len(list) > 0 {
					metadata[key] = list
				}
			}
			versions.Metadata[version] = metadata
		}
	}

	// A runtime without a latest layer is not listed, but its layers can
	// still be asked for by version.
	if latest == nil {
		return nil
	}
	for _, layer := range append(majors, latest) {
		layers.Index[layer["canonical"].(string)] = layer
	}
	if err := semver.Sort(versions.Versions); err != nil {
		return err
	}
	slices.Reverse(versions.Versions)
	versions.Latest = latest["sdk_version"].(string)
	layers.Versions[runtime] = versions
	return nil
}

// readLayer decodes a layer file. Numbers stay as written.
func (r *Registry) readLayer(name string) (Layer, error) {
	data, err := fs.ReadFile(r.fsys, name)
	if err != nil {
		return nil, err
	}
	var fields Layer
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&fields); err != nil {
		return nil, err
	}
	return fields, nil
}

// newLayer builds the layer of a file named <version>.json from its fields.
func newLayer(fields Layer, runtime, version string) (Layer, error) {
	canonical, _ := fields["canonical"].(string)
	sdkVersion, _ := fields["sdk_version"].(string)
	regions, _ := fields["regions"].([]any)
	if canonical == "" || regions == nil {
		return nil, errors.New("canonical or regions is missing")
	}
	sdk, err := semver.Parse(sdkVersion)
	if err != nil {
		return nil, fmt.Errorf("sdk_version: %w", err)
	}

	layer := maps.Clone(fields)
	layer["runtime"] = runtime
	layer["sdk_major"] = sdk.Major
	switch {
	case version == "latest":
	case isDigits(version):
		layer["canonical"] = canonical + ":v" + version
	default:
		layer["canonical"] = canonical + ":v" + sdkVersion
	}
	withLayerVersion := make([]any, len(regions))
	for i, region := range regions {
		region, ok := region.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("region %d is not an object", i)
		}
		region = maps.Clone(region)
		region["layer_version"] = region["version"]
		withLayerVersion[i] = region
	}
	layer["regions"] = withLayerVersion
	return layer, nil
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}
