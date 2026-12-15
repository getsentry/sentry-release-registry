package telemetry

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"
)

// Sentry reports errors to Sentry through the envelope endpoint. It sends
// error events only; it does not trace or profile.
type Sentry struct {
	endpoint    string
	auth        string
	environment string
	release     string
	serverName  string
	queue       chan []byte
	client      *http.Client
}

// NewSentryFromEnv configures reporting from SENTRY_DSN, SENTRY_ENVIRONMENT
// and SENTRY_RELEASE. Without a DSN it returns nil, and reporting does
// nothing.
func NewSentryFromEnv() *Sentry {
	dsn := os.Getenv("SENTRY_DSN")
	if dsn == "" {
		return nil
	}
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil || u.Host == "" {
		log.Printf("sentry: invalid SENTRY_DSN, error reporting is off")
		return nil
	}
	path := strings.TrimSuffix(u.Path, "/")
	i := strings.LastIndex(path, "/")
	projectID := path[i+1:]
	if projectID == "" {
		log.Printf("sentry: SENTRY_DSN has no project ID, error reporting is off")
		return nil
	}
	host, _ := os.Hostname()
	s := &Sentry{
		endpoint:    fmt.Sprintf("%s://%s%s/api/%s/envelope/", u.Scheme, u.Host, path[:i], projectID),
		auth:        fmt.Sprintf("Sentry sentry_version=7, sentry_client=release-registry-go/1.0, sentry_key=%s", u.User.Username()),
		environment: os.Getenv("SENTRY_ENVIRONMENT"),
		release:     os.Getenv("SENTRY_RELEASE"),
		serverName:  host,
		queue:       make(chan []byte, 100),
		client:      &http.Client{Timeout: 10 * time.Second},
	}
	go s.run()
	return s
}

func (s *Sentry) run() {
	for envelope := range s.queue {
		req, err := http.NewRequest(http.MethodPost, s.endpoint, bytes.NewReader(envelope))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/x-sentry-envelope")
		req.Header.Set("X-Sentry-Auth", s.auth)
		resp, err := s.client.Do(req)
		if err != nil {
			log.Printf("sentry: sending event failed: %v", err)
			continue
		}
		resp.Body.Close()
	}
}

type frame struct {
	Function string `json:"function"`
	Filename string `json:"filename"`
	AbsPath  string `json:"abs_path"`
	Lineno   int    `json:"lineno"`
	InApp    bool   `json:"in_app"`
}

// CaptureError reports err, and the request it happened in if any, without
// blocking. A full queue drops the event.
func (s *Sentry) CaptureError(err error, req *http.Request) {
	if s == nil || err == nil {
		return
	}
	pcs := make([]uintptr, 50)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	var stack []frame
	for {
		f, more := frames.Next()
		stack = append(stack, frame{
			Function: f.Function,
			Filename: f.File,
			AbsPath:  f.File,
			Lineno:   f.Line,
			InApp:    strings.Contains(f.Function, "api-server-go"),
		})
		if !more {
			break
		}
	}
	// Sentry wants the innermost frame last.
	for i, j := 0, len(stack)-1; i < j; i, j = i+1, j-1 {
		stack[i], stack[j] = stack[j], stack[i]
	}

	id := make([]byte, 16)
	_, _ = rand.Read(id)
	eventID := hex.EncodeToString(id)
	event := map[string]any{
		"event_id":    eventID,
		"timestamp":   float64(time.Now().UnixNano()) / 1e9,
		"platform":    "go",
		"level":       "error",
		"server_name": s.serverName,
		"exception": map[string]any{"values": []any{map[string]any{
			"type":       fmt.Sprintf("%T", err),
			"value":      err.Error(),
			"stacktrace": map[string]any{"frames": stack},
		}}},
	}
	if s.environment != "" {
		event["environment"] = s.environment
	}
	if s.release != "" {
		event["release"] = s.release
	}
	if req != nil {
		event["request"] = map[string]any{"method": req.Method, "url": req.URL.String()}
	}
	payload, mErr := json.Marshal(event)
	if mErr != nil {
		return
	}
	var envelope bytes.Buffer
	fmt.Fprintf(&envelope, `{"event_id":%q,"sent_at":%q}`+"\n", eventID, time.Now().UTC().Format(time.RFC3339))
	fmt.Fprintf(&envelope, `{"type":"event","length":%d}`+"\n", len(payload))
	envelope.Write(payload)
	envelope.WriteByte('\n')
	select {
	case s.queue <- envelope.Bytes():
	default:
	}
}
