package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The Go server has its own clients for DogStatsD and Sentry. These tests
// start it with a stand-in for each and check what arrives there.

func startGoWith(t *testing.T, env ...string) string {
	t.Helper()
	if serverBinary == "" {
		t.Skip("needs the Go server, not a deployment")
	}
	fixture, err := filepath.Abs("testdata/registry")
	if err != nil {
		t.Fatal(err)
	}
	url, err := startGo(fixture, env...)
	if err != nil {
		t.Fatal(err)
	}
	return url
}

func TestMetrics(t *testing.T) {
	agent, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	_, port, _ := net.SplitHostPort(agent.LocalAddr().String())

	url := startGoWith(t, "DD_DOGSTATSD_DISABLE=", "DD_AGENT_HOST=127.0.0.1", "DD_DOGSTATSD_PORT="+port,
		"DD_ENV=test", "DATADOG_TAGS=team:sdk")
	for _, path := range []string{"/sdks/sentry.python/latest", "/packages/npm:@sentry/browser/latest", "/nope"} {
		if _, err := fetch(url, get(path)); err != nil {
			t.Fatal(err)
		}
	}

	want := map[string]bool{
		"release_registry.request:1|c|#route:/sdks/{sdk_id}/{version},team:sdk,env:test": false,
		"release_registry.request:1|c|#route:/packages/{package...},team:sdk,env:test":   false,
		"release_registry.request:1|c|#team:sdk,env:test":                                false,
	}
	agent.SetReadDeadline(time.Now().Add(10 * time.Second))
	buf := make([]byte, 1500)
	for missing := len(want); missing > 0; {
		n, _, err := agent.ReadFrom(buf)
		if err != nil {
			t.Fatalf("%v; received: %v", err, want)
		}
		if seen, ok := want[string(buf[:n])]; ok && !seen {
			want[string(buf[:n])] = true
			missing--
		}
	}
}

func TestSentry(t *testing.T) {
	type envelope struct {
		path, auth string
		body       []byte
	}
	envelopes := make(chan envelope, 10)
	sentry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		envelopes <- envelope{r.URL.Path, r.Header.Get("X-Sentry-Auth"), body}
	}))
	defer sentry.Close()

	dsn := strings.Replace(sentry.URL, "http://", "http://public-key@", 1) + "/42"
	url := startGoWith(t, "SENTRY_DSN="+dsn, "SENTRY_ENVIRONMENT=test", "SENTRY_RELEASE=abc")

	// A version of this package is not semver, so listing them fails.
	resp, err := fetch(url, get("/packages/npm:bad-version/versions"))
	if err != nil {
		t.Fatal(err)
	}
	if resp.status != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", resp.status)
	}

	var got envelope
	select {
	case got = <-envelopes:
	case <-time.After(10 * time.Second):
		t.Fatal("no event arrived")
	}
	if got.path != "/api/42/envelope/" {
		t.Errorf("path %q", got.path)
	}
	if !strings.Contains(got.auth, "sentry_key=public-key") {
		t.Errorf("X-Sentry-Auth %q", got.auth)
	}

	// An envelope is a header, an item header and the item, one per line.
	lines := bufio.NewReader(bytes.NewReader(got.body))
	var header struct {
		EventID string `json:"event_id"`
	}
	var item struct {
		Type   string `json:"type"`
		Length int    `json:"length"`
	}
	var event struct {
		EventID     string `json:"event_id"`
		Level       string `json:"level"`
		Environment string `json:"environment"`
		Release     string `json:"release"`
		Exception   struct {
			Values []struct {
				Value string `json:"value"`
			} `json:"values"`
		} `json:"exception"`
		Extra map[string]any `json:"extra"`
	}
	var payload []byte
	for _, v := range []any{&header, &item, &event} {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			t.Fatalf("envelope %q: %v", got.body, err)
		}
		if err := json.Unmarshal(line, v); err != nil {
			t.Fatalf("envelope line %q: %v", line, err)
		}
		payload = bytes.TrimSuffix(line, []byte("\n"))
	}
	if len(header.EventID) != 32 || header.EventID != event.EventID {
		t.Errorf("event IDs %q and %q", header.EventID, event.EventID)
	}
	if item.Type != "event" || item.Length != len(payload) {
		t.Errorf("item %+v for a payload of %d bytes", item, len(payload))
	}
	if event.Level != "error" || event.Environment != "test" || event.Release != "abc" {
		t.Errorf("event %+v", event)
	}
	if len(event.Exception.Values) != 1 || !strings.Contains(event.Exception.Values[0].Value, "not a semantic version") {
		t.Errorf("exception %+v", event.Exception)
	}
	if event.Extra["url"] != "/packages/npm:bad-version/versions" {
		t.Errorf("extra %v", event.Extra)
	}
}
