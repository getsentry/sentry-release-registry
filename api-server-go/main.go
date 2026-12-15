// Command api-server-go serves the release registry API.
//
// Environment:
//
//	PORT                   port to listen on (default 8000, as granian's was;
//	                       Cloud Run sets it)
//	HOST                   address to listen on (default 0.0.0.0)
//	REGISTRY_ROOT          checkout of this repository to serve (default .)
//	SENTRY_DSN, SENTRY_ENVIRONMENT, SENTRY_RELEASE
//	DD_AGENT_HOST, DD_DOGSTATSD_PORT, DD_DOGSTATSD_DISABLE, DATADOG_TAGS,
//	DD_ENV, DD_SERVICE, DD_VERSION, METRICS_PREFIX
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/getsentry/sentry-release-registry/api-server-go/internal/server"
	"github.com/getsentry/sentry-release-registry/api-server-go/internal/telemetry"
)

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func main() {
	check := flag.Bool("check", false, "load the registry, then exit; fails if it cannot be served")
	flag.Parse()
	log.SetFlags(0)

	srv, err := server.New(server.Config{
		Root:    env("REGISTRY_ROOT", "."),
		Metrics: telemetry.NewMetricsFromEnv(),
		Sentry:  telemetry.NewSentryFromEnv(),
	})
	if err != nil {
		log.Fatalf("starting: %v", err)
	}
	if *check {
		log.Printf("registry at %s loaded", env("REGISTRY_ROOT", "."))
		return
	}

	addr := net.JoinHostPort(env("HOST", "0.0.0.0"), env("PORT", "8000"))
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		// Cloud Run gives a container 10 seconds after SIGTERM.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}()

	log.Printf("listening on http://%s", addr)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("serving: %v", err)
	}
}
