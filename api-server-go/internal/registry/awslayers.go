package registry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/getsentry/sentry-release-registry/api-server-go/internal/semver"
)

// Layer is an AWS Lambda layer as served: the file's fields plus
// "canonical", "runtime", "sdk_major" and "layer_version" per region.
type Layer map[string]any

// VersionIndex lists the SDK versions that have a layer for a runtime.
type VersionIndex struct {
	Runtime         string                     `json:"runtime"`
	Latest          string                     `json:"latest"`
	Versions        []string                   `json:"versions"` // newest first
	VersionMetadata map[string]VersionMetadata `json:"version_metadata"`
}

// VersionMetadata describes the layer of one SDK version.
type VersionMetadata struct {
	SDKVersion              string   `json:"sdk_version"`
	CompatibleRuntimes      []string `json:"compatible_runtimes,omitempty"`
	CompatibleArchitectures []string `json:"compatible_architectures,omitempty"`
}

// AWSLambdaLayers holds every layer response. Layer files change only with a
// new deployment, so they are read once at start-up.
type AWSLambdaLayers struct {
	// Latest has the latest layer of each runtime by canonical name, with
	// only "region" and "version" per region.
	Latest map[string]Layer
	// Index has the latest layer and one per SDK major version of each
	// runtime, by canonical name such as "aws-layer:python:v2".
	Index map[string]Layer
	// Versions has the version index of each runtime.
	Versions map[string]VersionIndex
	// layers has every layer by runtime and file name without ".json":
	// "latest", a major ("2"), a minor ("2.1") or a full version.
	layers map[string]map[string]Layer
}

// Layer returns the layer of a runtime for a file name without ".json".
func (l *AWSLambdaLayers) Layer(runtime, version string) (Layer, bool) {
	layer, ok := l.layers[runtime][version]
	return layer, ok
}

type layerFile struct {
	fields     Layer
	Canonical  string           `json:"canonical"`
	SDKVersion string           `json:"sdk_version"`
	Regions    []map[string]any `json:"regions"`
}

func readLayer(path string) (*layerFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f layerFile
	// Decode twice: into fields to serve everything as is, and into the
	// struct for the fields used here. UseNumber keeps numbers exact.
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&f.fields); err != nil {
		return nil, err
	}
	dec = json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&f); err != nil {
		return nil, err
	}
	return &f, nil
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// LoadAWSLambdaLayers reads aws-lambda-layers/<runtime>/*.json.
func (r *Registry) LoadAWSLambdaLayers() (*AWSLambdaLayers, error) {
	out := &AWSLambdaLayers{
		Latest:   map[string]Layer{},
		Index:    map[string]Layer{},
		Versions: map[string]VersionIndex{},
		layers:   map[string]map[string]Layer{},
	}
	root := filepath.Join(r.root, "aws-lambda-layers")
	runtimes, err := listDir(root)
	if err != nil {
		return nil, err
	}
	for _, runtime := range runtimes {
		names, err := listDir(filepath.Join(root, runtime))
		if err != nil {
			return nil, err
		}
		out.layers[runtime] = map[string]Layer{}
		index := VersionIndex{Runtime: runtime, Versions: []string{}, VersionMetadata: map[string]VersionMetadata{}}
		var latest Layer
		var majors []Layer

		for _, name := range names {
			version, ok := strings.CutSuffix(name, ".json")
			if !ok || name == "base.json" {
				continue
			}
			f, err := readLayer(filepath.Join(root, runtime, name))
			if err != nil {
				return nil, fmt.Errorf("aws-lambda-layers/%s/%s: %w", runtime, name, err)
			}
			layer, err := f.normalize(runtime, version)
			if err != nil {
				return nil, fmt.Errorf("aws-lambda-layers/%s/%s: %w", runtime, name, err)
			}
			out.layers[runtime][version] = layer

			switch {
			case version == "latest":
				latest = layer
				out.Latest[f.Canonical] = f.summary()
			case isDigits(version):
				majors = append(majors, layer)
			default:
				if _, err := semver.Parse(version); err != nil {
					continue // minor versions such as "2.1" are served but not listed
				}
				index.Versions = append(index.Versions, version)
				var meta VersionMetadata
				if err := remarshal(f.fields, &meta); err != nil {
					return nil, fmt.Errorf("aws-lambda-layers/%s/%s: %w", runtime, name, err)
				}
				index.VersionMetadata[version] = meta
			}
		}

		if latest == nil {
			continue
		}
		out.Index[latest["canonical"].(string)] = latest
		for _, m := range majors {
			out.Index[m["canonical"].(string)] = m
		}
		slices.SortStableFunc(index.Versions, func(a, b string) int {
			va, _ := semver.Parse(a)
			vb, _ := semver.Parse(b)
			return semver.Compare(vb, va)
		})
		index.Latest = latest["sdk_version"].(string)
		out.Versions[runtime] = index
	}
	return out, nil
}

// normalize builds the served layer. The canonical name of any file but
// latest.json gets a version suffix: the major for "2.json", otherwise the
// SDK version.
func (f *layerFile) normalize(runtime, version string) (Layer, error) {
	sdkVersion, err := semver.Parse(f.SDKVersion)
	if err != nil {
		return nil, err
	}
	if f.Canonical == "" {
		return nil, fmt.Errorf("canonical is missing")
	}
	canonical := f.Canonical
	switch {
	case version == "latest":
	case isDigits(version):
		canonical += ":v" + version
	default:
		canonical += ":v" + f.SDKVersion
	}

	regions := make([]any, len(f.Regions))
	for i, region := range f.Regions {
		v, ok := region["version"]
		if !ok {
			return nil, fmt.Errorf("region %d has no version", i)
		}
		r := maps.Clone(region)
		r["layer_version"] = v
		regions[i] = r
	}

	layer := maps.Clone(f.fields)
	layer["canonical"] = canonical
	layer["runtime"] = runtime
	layer["regions"] = regions
	layer["sdk_major"] = sdkVersion.Major
	return layer, nil
}

// summary is the latest layer as listed by /aws-lambda-layers.
func (f *layerFile) summary() Layer {
	regions := make([]any, len(f.Regions))
	for i, region := range f.Regions {
		regions[i] = map[string]any{"region": region["region"], "version": region["version"]}
	}
	layer := maps.Clone(f.fields)
	layer["regions"] = regions
	return layer
}

func remarshal(from, to any) error {
	data, err := json.Marshal(from)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, to)
}
