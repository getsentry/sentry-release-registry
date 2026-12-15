// Package server serves the release registry over HTTP.
package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/getsentry/sentry-release-registry/api-server-go/internal/registry"
	"github.com/getsentry/sentry-release-registry/api-server-go/internal/telemetry"
)

// Config configures a Server.
type Config struct {
	Root    string // checkout of this repository
	Metrics *telemetry.Metrics
	Sentry  *telemetry.Sentry
}

// Server is the release registry API.
type Server struct {
	registry *registry.Registry
	layers   *registry.AWSLambdaLayers
	metrics  *telemetry.Metrics
	sentry   *telemetry.Sentry

	// The listings read hundreds of files and the data never changes while
	// the server runs, so they are built once.
	sdks, sdksStrict, packages, packagesStrict, apps memo[map[string]json.RawMessage]
}

// New reads the data the server precomputes. An error means the checkout
// cannot be served.
func New(cfg Config) (*Server, error) {
	s := &Server{metrics: cfg.Metrics, sentry: cfg.Sentry}
	s.registry = registry.New(cfg.Root, func(err error) {
		log.Printf("warning: %v", err)
		s.sentry.CaptureError(err, nil)
	})
	layers, err := s.registry.LoadAWSLambdaLayers()
	if err != nil {
		return nil, fmt.Errorf("loading AWS Lambda layers: %w", err)
	}
	s.layers = layers
	return s, nil
}

// memo keeps the first successful result of a computation. Unlike
// sync.OnceValues it retries after an error.
type memo[T any] struct {
	mu    sync.Mutex
	done  bool
	value T
}

func (m *memo[T]) get(compute func() (T, error)) (T, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done {
		return m.value, nil
	}
	v, err := compute()
	if err == nil {
		m.value, m.done = v, true
	}
	return v, err
}

var errBadRequest = errors.New("bad request")

const htmlType = "text/html; charset=utf-8"

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Headers", "sentry-trace, baggage")

	path := "/" + strings.TrimLeft(r.URL.Path, "/")
	rt, params, ok := match(path)
	if ok {
		s.metrics.Increment("request", "route:"+rt.name)
	} else {
		s.metrics.Increment("request")
	}

	method := r.Method
	if method == http.MethodOptions {
		// CORS preflight, answered for any path.
		h.Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		write(w, http.StatusOK, htmlType, nil)
		return
	}
	if !ok {
		// A URL with repeated slashes redirects to the one without.
		merged := repeatedSlashes.ReplaceAllString(path, "/")
		if _, _, ok := match(merged); ok && merged != path {
			if method != http.MethodGet && method != http.MethodHead {
				methodNotAllowed(w)
				return
			}
			redirect(w, http.StatusPermanentRedirect, s.absoluteURL(r, merged))
			return
		}
		writeError(w, http.StatusNotFound)
		return
	}
	if method != http.MethodGet && method != http.MethodHead {
		methodNotAllowed(w)
		return
	}

	defer func() {
		if p := recover(); p != nil {
			s.internalError(w, r, fmt.Errorf("panic: %v", p))
		}
	}()
	err := rt.handler(s, w, r, params)
	switch {
	case err == nil:
	case errors.Is(err, registry.ErrNotFound):
		writeError(w, http.StatusNotFound)
	case errors.Is(err, errBadRequest):
		writeError(w, http.StatusBadRequest)
	default:
		s.internalError(w, r, err)
	}
}

var repeatedSlashes = regexp.MustCompile(`/{2,}`)

// absoluteURL is the URL of path on the host the request was sent to.
func (s *Server) absoluteURL(r *http.Request, path string) string {
	scheme := "http"
	if r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	host := strings.ToLower(strings.TrimSuffix(r.Host, ":80"))
	u := url.URL{Scheme: scheme, Host: host, Path: path, RawQuery: r.URL.RawQuery}
	return u.String()
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("error: %s %s: %v", r.Method, r.URL.RequestURI(), err)
	s.sentry.CaptureError(err, r)
	writeError(w, http.StatusInternalServerError)
}

// write sends a complete response. The length is always set, also for HEAD.
func write(w http.ResponseWriter, status int, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body) // net/http discards the body of a HEAD response
}

func writeJSON(w http.ResponseWriter, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	write(w, http.StatusOK, "application/json", buf.Bytes())
	return nil
}

var errorPages = map[int]string{
	http.StatusBadRequest:          "The browser (or proxy) sent a request that this server could not understand.",
	http.StatusNotFound:            "The requested URL was not found on the server. If you entered the URL manually please check your spelling and try again.",
	http.StatusMethodNotAllowed:    "The method is not allowed for the requested URL.",
	http.StatusInternalServerError: "The server encountered an internal error and was unable to complete your request. Either the server is overloaded or there is an error in the application.",
}

func writeError(w http.ResponseWriter, status int) {
	text := http.StatusText(status)
	body := fmt.Sprintf("<!doctype html>\n<html lang=en>\n<title>%d %s</title>\n<h1>%s</h1>\n<p>%s</p>\n",
		status, text, text, errorPages[status])
	write(w, status, htmlType, []byte(body))
}

func methodNotAllowed(w http.ResponseWriter) {
	w.Header().Set("Allow", "GET, HEAD, OPTIONS")
	writeError(w, http.StatusMethodNotAllowed)
}

func redirect(w http.ResponseWriter, status int, location string) {
	w.Header().Set("Location", location)
	l := html.EscapeString(location)
	body := "<!doctype html>\n<html lang=en>\n<title>Redirecting...</title>\n<h1>Redirecting...</h1>\n" +
		`<p>You should be redirected automatically to the target URL: <a href="` + l + `">` + l +
		"</a>. If not, click the link.\n"
	write(w, status, htmlType, []byte(body))
}
