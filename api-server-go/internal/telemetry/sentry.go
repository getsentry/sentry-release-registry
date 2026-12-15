package telemetry

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// SentryHandler is a [slog.Handler] that reports every record of level
// Error and above to Sentry, as an event with the record's message and
// attributes. If an attribute holds an error, it is the event's exception.
//
// It reports errors only: no traces, profiles or sessions.
type SentryHandler struct {
	*sentry // shared with the handlers that WithAttrs and WithGroup return
	attrs   []slog.Attr
	group   string // prefix for attribute keys
}

type sentry struct {
	endpoint string
	auth     string
	base     map[string]any // in every event
	client   *http.Client
	queue    chan []byte
	pending  sync.WaitGroup
}

// NewSentryHandler returns a handler that sends to the project of a DSN.
// The environment and release are added to every event unless empty.
func NewSentryHandler(dsn, environment, release string) (*SentryHandler, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return nil, fmt.Errorf("sentry DSN: %w", err)
	}
	// https://<key>@<host>[/<path>]/<project>
	project := path.Base(u.Path)
	if u.User.Username() == "" || u.Host == "" || project == "/" || project == "." {
		return nil, errors.New("sentry DSN: need https://<key>@<host>/<project>")
	}
	u.Path = path.Join(path.Dir(u.Path), "api", project, "envelope") + "/"
	key := u.User.Username()
	u.User = nil

	s := &sentry{
		endpoint: u.String(),
		auth:     "Sentry sentry_version=7, sentry_client=release-registry/1.0, sentry_key=" + key,
		base:     map[string]any{"platform": "go", "logger": "slog"},
		client:   &http.Client{Timeout: 10 * time.Second},
		queue:    make(chan []byte, 100),
	}
	if environment != "" {
		s.base["environment"] = environment
	}
	if release != "" {
		s.base["release"] = release
	}
	if host, err := os.Hostname(); err == nil {
		s.base["server_name"] = host
	}
	go s.send()
	return &SentryHandler{sentry: s}, nil
}

func (h *SentryHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelError
}

func (h *SentryHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h2 := *h
	h2.attrs = slices.Clip(h.attrs)
	for _, a := range attrs {
		a.Key = h.group + a.Key
		h2.attrs = append(h2.attrs, a)
	}
	return &h2
}

func (h *SentryHandler) WithGroup(name string) slog.Handler {
	h2 := *h
	h2.group += name + "."
	return &h2
}

func (h *SentryHandler) Handle(_ context.Context, r slog.Record) error {
	event := maps.Clone(h.base)
	event["event_id"] = eventID()
	event["timestamp"] = r.Time.UTC().Format(time.RFC3339Nano)
	event["level"] = "error"
	event["logentry"] = map[string]any{"formatted": r.Message}

	attrs := slices.Clip(h.attrs)
	r.Attrs(func(a slog.Attr) bool {
		a.Key = h.group + a.Key
		attrs = append(attrs, a)
		return true
	})
	extra := map[string]string{}
	for _, a := range attrs {
		v := a.Value.Resolve()
		if err, ok := v.Any().(error); ok && event["exception"] == nil {
			event["exception"] = map[string]any{"values": []any{exception(err, r.PC)}}
			continue
		}
		extra[a.Key] = v.String()
	}
	if len(extra) > 0 {
		event["extra"] = extra
	}

	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	// An envelope: a header, then for each item a header and a payload.
	var envelope bytes.Buffer
	enc := json.NewEncoder(&envelope)
	enc.Encode(map[string]any{"event_id": event["event_id"], "sent_at": time.Now().UTC().Format(time.RFC3339)})
	enc.Encode(map[string]any{"type": "event", "length": len(payload)})
	envelope.Write(payload)
	envelope.WriteByte('\n')

	h.pending.Add(1)
	select {
	case h.queue <- envelope.Bytes():
	default: // Sentry is slower than the errors come in: drop this one
		h.pending.Done()
	}
	return nil
}

// exception describes an error for Sentry. Its stack trace is the one
// frame that slog records: where the error was logged.
func exception(err error, pc uintptr) map[string]any {
	exc := map[string]any{
		"type":  strings.TrimPrefix(fmt.Sprintf("%T", err), "*"),
		"value": err.Error(),
	}
	if pc != 0 {
		f, _ := runtime.CallersFrames([]uintptr{pc}).Next()
		exc["stacktrace"] = map[string]any{"frames": []any{map[string]any{
			"function": f.Function,
			"abs_path": f.File,
			"filename": path.Base(f.File),
			"lineno":   f.Line,
			"in_app":   true,
		}}}
	}
	return exc
}

func eventID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func (s *sentry) send() {
	for envelope := range s.queue {
		req, err := http.NewRequest(http.MethodPost, s.endpoint, bytes.NewReader(envelope))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-sentry-envelope")
			req.Header.Set("X-Sentry-Auth", s.auth)
			var resp *http.Response
			if resp, err = s.client.Do(req); err == nil {
				resp.Body.Close()
			}
		}
		if err != nil {
			// Not through slog, which would report the failure to Sentry.
			fmt.Fprintln(os.Stderr, "sentry: sending an event failed:", err)
		}
		s.pending.Done()
	}
}

// Flush waits until the events reported so far are sent, or ctx is done.
func (h *SentryHandler) Flush(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		h.pending.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}
