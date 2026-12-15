package server

import (
	"net/http"
	"slices"
	"strings"
)

type handlerFunc func(s *Server, w http.ResponseWriter, r *http.Request, params []string) error

type route struct {
	name    string // the route's pattern, used as the metrics route tag
	handler handlerFunc
}

// match finds the route for a path, which starts with a single slash, and
// returns its parameters.
func match(path string) (route, []string, bool) {
	segs := strings.Split(path[1:], "/")
	if segs[0] == "packages" && len(segs) >= 3 {
		// The package name runs up to the last segment and may contain
		// slashes, as in /packages/npm:@sentry/browser/latest.
		last := len(segs) - 1
		if segs[1] == "" || segs[last] == "" {
			return route{}, nil, false
		}
		pkg := strings.Join(segs[1:last], "/")
		if segs[last] == "versions" {
			return route{"/packages/<path:package>/versions", handlePackageVersions}, []string{pkg}, true
		}
		return route{"/packages/<path:package>/<version>", handlePackage}, []string{pkg, segs[last]}, true
	}
	if slices.Contains(segs, "") {
		return route{}, nil, false
	}
	switch {
	case len(segs) == 1:
		switch segs[0] {
		case "sdks":
			return route{"/sdks", handleSDKs}, nil, true
		case "packages":
			return route{"/packages", handlePackages}, nil, true
		case "apps":
			return route{"/apps", handleApps}, nil, true
		case "marketing-slugs":
			return route{"/marketing-slugs", handleMarketingSlugs}, nil, true
		case "aws-lambda-layers":
			return route{"/aws-lambda-layers", handleAWSLayers}, nil, true
		case "healthz":
			return route{"/healthz", handleHealthz}, nil, true
		}
	case len(segs) == 2 && segs[0] == "marketing-slugs":
		return route{"/marketing-slugs/<slug>", handleMarketingSlug}, segs[1:], true
	case len(segs) == 2 && segs[0] == "aws-lambda-layers" && segs[1] == "index":
		return route{"/aws-lambda-layers/index", handleAWSLayersIndex}, nil, true
	case len(segs) == 3:
		switch {
		case segs[0] == "sdks" && segs[2] == "versions":
			return route{"/sdks/<sdk_id>/versions", handleSDKVersions}, segs[1:2], true
		case segs[0] == "sdks":
			return route{"/sdks/<sdk_id>/<version>", handleSDK}, segs[1:], true
		case segs[0] == "apps":
			return route{"/apps/<app_id>/<version>", handleApp}, segs[1:], true
		case segs[0] == "aws-lambda-layers" && segs[2] == "versions":
			return route{"/aws-lambda-layers/<runtime>/versions", handleAWSLayerVersions}, segs[1:2], true
		case segs[0] == "aws-lambda-layers":
			return route{"/aws-lambda-layers/<runtime>/<version>", handleAWSLayer}, segs[1:], true
		}
	}
	return route{}, nil, false
}
