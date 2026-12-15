// Package telemetry sends metrics to a DogStatsD agent and errors to Sentry,
// using only the standard library.
package telemetry

import (
	"net"
	"os"
	"strings"
)

// Metrics sends counters to DogStatsD over UDP, as the Python server did
// through the datadog package. Sends never block and errors are ignored.
type Metrics struct {
	prefix string
	tags   []string
	conn   net.Conn
}

// NewMetricsFromEnv configures metrics like datadog's DogStatsd defaults:
// DD_AGENT_HOST (default localhost), DD_DOGSTATSD_PORT (default 8125),
// constant tags from DATADOG_TAGS, DD_ENV, DD_SERVICE and DD_VERSION, and
// the metric prefix from METRICS_PREFIX (default release_registry).
//
// Set DD_DOGSTATSD_DISABLE=1 to turn metrics off.
func NewMetricsFromEnv() *Metrics {
	m := &Metrics{prefix: envOr("METRICS_PREFIX", "release_registry")}
	if os.Getenv("DD_DOGSTATSD_DISABLE") == "1" {
		return m
	}
	if t := os.Getenv("DATADOG_TAGS"); t != "" {
		for _, tag := range strings.Split(t, ",") {
			if tag = strings.TrimSpace(tag); tag != "" {
				m.tags = append(m.tags, tag)
			}
		}
	}
	for _, kv := range [][2]string{{"env", "DD_ENV"}, {"service", "DD_SERVICE"}, {"version", "DD_VERSION"}} {
		if v := os.Getenv(kv[1]); v != "" {
			m.tags = append(m.tags, kv[0]+":"+v)
		}
	}
	addr := net.JoinHostPort(envOr("DD_AGENT_HOST", "localhost"), envOr("DD_DOGSTATSD_PORT", "8125"))
	if conn, err := net.Dial("udp", addr); err == nil {
		m.conn = conn
	}
	return m
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// Increment adds one to a counter.
func (m *Metrics) Increment(name string, tags ...string) {
	if m == nil || m.conn == nil {
		return
	}
	var b strings.Builder
	b.WriteString(m.prefix)
	b.WriteByte('.')
	b.WriteString(name)
	b.WriteString(":1|c")
	all := append(append([]string(nil), tags...), m.tags...)
	if len(all) > 0 {
		b.WriteString("|#")
		b.WriteString(strings.Join(all, ","))
	}
	_, _ = m.conn.Write([]byte(b.String()))
}
