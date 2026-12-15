// Package telemetry sends metrics to a DogStatsD agent and errors to Sentry.
package telemetry

import (
	"cmp"
	"log/slog"
	"net"
	"os"
	"slices"
	"strings"
)

// Metrics sends counters to a DogStatsD agent over UDP. Sending never
// blocks, and a nil *Metrics sends nothing.
type Metrics struct {
	conn   net.Conn
	prefix string
	tags   []string // on every metric
}

// NewMetrics reads the agent's address and the tags for every metric from
// the environment, with the variables and defaults of Datadog's clients:
//
//   - DD_AGENT_HOST (localhost) and DD_DOGSTATSD_PORT (8125)
//   - DATADOG_TAGS, a comma-separated list
//   - DD_ENV, DD_SERVICE, DD_VERSION and DD_ENTITY_ID
//   - METRICS_PREFIX (release_registry)
//
// DD_DOGSTATSD_DISABLE=1 turns metrics off.
func NewMetrics() *Metrics {
	if os.Getenv("DD_DOGSTATSD_DISABLE") == "1" {
		return nil
	}
	addr := net.JoinHostPort(
		cmp.Or(os.Getenv("DD_AGENT_HOST"), "localhost"),
		cmp.Or(os.Getenv("DD_DOGSTATSD_PORT"), "8125"),
	)
	conn, err := net.Dial("udp", addr)
	if err != nil {
		slog.Warn("metrics are off", "agent", addr, "err", err)
		return nil
	}

	m := &Metrics{conn: conn, prefix: cmp.Or(os.Getenv("METRICS_PREFIX"), "release_registry")}
	for tag := range strings.SplitSeq(os.Getenv("DATADOG_TAGS"), ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			m.tags = append(m.tags, tag)
		}
	}
	for _, t := range []struct{ name, env string }{
		{"dd.internal.entity_id", "DD_ENTITY_ID"},
		{"env", "DD_ENV"},
		{"service", "DD_SERVICE"},
		{"version", "DD_VERSION"},
	} {
		if v := os.Getenv(t.env); v != "" {
			m.tags = append(m.tags, t.name+":"+v)
		}
	}
	return m
}

// Increment adds one to the counter name.
func (m *Metrics) Increment(name string, tags ...string) {
	if m == nil {
		return
	}
	datagram := m.prefix + "." + name + ":1|c"
	if tags = slices.Concat(tags, m.tags); len(tags) > 0 {
		datagram += "|#" + strings.Join(tags, ",")
	}
	_, _ = m.conn.Write([]byte(datagram)) // UDP: a lost metric is fine
}
