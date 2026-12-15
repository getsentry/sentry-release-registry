// Package server serves the release registry over HTTP.
package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"

	"github.com/getsentry/sentry-release-registry/api-server-go/internal/registry"
	"github.com/getsentry/sentry-release-registry/api-server-go/internal/telemetry"
)

type server struct {
	registry *registry.Registry
	layers   *registry.AWSLambdaLayers

	// The listings read a file per package. The registry does not change
	// while the server runs, so each is built once, on first use.
	sdks, sdksStrict, packages, packagesStrict, apps func() ([]byte, error)
}

// New returns the handler for the API. It fails if the AWS Lambda layers,
// which it reads up front, are not in order.
func New(reg *registry.Registry, metrics *telemetry.Metrics) (http.Handler, error) {
	layers, err := reg.AWSLambdaLayers()
	if err != nil {
		return nil, err
	}
	s := &server{
		registry:       reg,
		layers:         layers,
		sdks:           listing(func() (any, error) { return reg.SDKs(false) }),
		sdksStrict:     listing(func() (any, error) { return reg.SDKs(true) }),
		packages:       listing(func() (any, error) { return reg.Packages(false) }),
		packagesStrict: listing(func() (any, error) { return reg.Packages(true) }),
		apps:           listing(func() (any, error) { return reg.Apps() }),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.Handle("GET /sdks", handler(s.listSDKs))
	mux.Handle("GET /sdks/{sdk_id}/versions", handler(s.sdkVersions))
	mux.Handle("GET /sdks/{sdk_id}/{version}", handler(s.sdk))
	mux.Handle("GET /packages", handler(s.listPackages))
	mux.Handle("GET /packages/{package...}", handler(s.pkg))
	mux.Handle("GET /apps", handler(s.listApps))
	mux.Handle("GET /apps/{app_id}/{version}", handler(s.app))
	mux.Handle("GET /marketing-slugs", handler(s.marketingSlugs))
	mux.Handle("GET /marketing-slugs/{slug}", handler(s.marketingSlug))
	mux.Handle("GET /aws-lambda-layers", handler(s.latestLayers))
	mux.Handle("GET /aws-lambda-layers/index", handler(s.layerIndex))
	mux.Handle("GET /aws-lambda-layers/{runtime}/versions", handler(s.layerVersions))
	mux.Handle("GET /aws-lambda-layers/{runtime}/{version}", handler(s.layer))

	return observe(metrics, cors(mux)), nil
}

// listing returns a function that builds a listing once and returns it as
// JSON from then on.
func listing(build func() (any, error)) func() ([]byte, error) {
	return sync.OnceValues(func() ([]byte, error) {
		v, err := build()
		if err != nil {
			return nil, err
		}
		return encodeJSON(v)
	})
}

// handler is an [http.Handler] that can fail.
type handler func(w http.ResponseWriter, r *http.Request) error

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	err := h(w, r)
	switch {
	case err == nil:
	case errors.Is(err, registry.ErrNotFound):
		http.NotFound(w, r)
	case errors.Is(err, errBadRequest):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		slog.ErrorContext(r.Context(), "request failed", "err", err, "method", r.Method, "url", r.URL.String())
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
	}
}

var errBadRequest = errors.New("bad request")

func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // keep "&" in URLs readable
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeJSON(w http.ResponseWriter, v any) error {
	body, err := encodeJSON(v)
	if err != nil {
		return err
	}
	return writeJSONBytes(w, body)
}

func writeJSONBytes(w http.ResponseWriter, body []byte) error {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, err := w.Write(body)
	return err
}

// cors lets any website read the API, and send Sentry's tracing headers
// along. It answers preflight requests for every path.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Headers", "sentry-trace, baggage")
		if r.Method == http.MethodOptions {
			h.Set("Access-Control-Allow-Methods", "GET, OPTIONS")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// observe counts requests by route, and turns a panic into a logged error
// and a 500.
func observe(metrics *telemetry.Metrics, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			// The mux has set r.Pattern by now, if a route matched.
			if _, route, ok := strings.Cut(r.Pattern, " "); ok {
				metrics.Increment("request", "route:"+route)
			} else {
				metrics.Increment("request")
			}

			p := recover()
			if p == nil {
				return
			}
			if p == http.ErrAbortHandler {
				panic(p)
			}
			slog.ErrorContext(r.Context(), "request panicked", "err", fmt.Errorf("panic: %v", p),
				"method", r.Method, "url", r.URL.String(), "stack", string(debug.Stack()))
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}()
		next.ServeHTTP(w, r)
	})
}
