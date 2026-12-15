// Command api-server-go serves the release registry API.
//
// It is configured through the environment:
//
//	PORT            port to listen on (default 8000; Cloud Run sets it)
//	REGISTRY_ROOT   checkout of this repository to serve (default ".")
//	SENTRY_DSN      where to report errors (default: nowhere), along with
//	                SENTRY_ENVIRONMENT and SENTRY_RELEASE
//
// See [telemetry.NewMetrics] for the variables that configure metrics.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/getsentry/sentry-release-registry/api-server-go/internal/registry"
	"github.com/getsentry/sentry-release-registry/api-server-go/internal/server"
	"github.com/getsentry/sentry-release-registry/api-server-go/internal/telemetry"
)

func main() {
	check := flag.Bool("check", false, "load the registry and exit, without serving it")
	flag.Parse()

	if err := run(*check); err != nil {
		slog.Error("exiting", "err", err)
		os.Exit(1)
	}
}

func run(check bool) error {
	logs := slog.Handler(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{ReplaceAttr: cloudLogging}))
	if dsn := os.Getenv("SENTRY_DSN"); dsn != "" {
		sentry, err := telemetry.NewSentryHandler(dsn, os.Getenv("SENTRY_ENVIRONMENT"), os.Getenv("SENTRY_RELEASE"))
		if err != nil {
			return err
		}
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			sentry.Flush(ctx)
		}()
		logs = slog.NewMultiHandler(logs, sentry)
	}
	slog.SetDefault(slog.New(logs))

	// A Root keeps file names from requests inside the checkout.
	root, err := os.OpenRoot(cmp.Or(os.Getenv("REGISTRY_ROOT"), "."))
	if err != nil {
		return err
	}
	defer root.Close()

	handler, err := server.New(registry.New(root.FS()), telemetry.NewMetrics())
	if err != nil {
		return fmt.Errorf("loading the registry: %w", err)
	}
	if check {
		return nil
	}

	srv := &http.Server{
		Addr:              ":" + cmp.Or(os.Getenv("PORT"), "8000"),
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ListenAndServe() }()
	slog.Info("listening", "addr", srv.Addr)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	// Cloud Run stops a container 10 seconds after SIGTERM.
	slog.Info("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		return err
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// cloudLogging names the level and message of a log record as Cloud Logging
// expects them, so that it shows records with their severity.
func cloudLogging(groups []string, a slog.Attr) slog.Attr {
	if len(groups) > 0 {
		return a
	}
	switch a.Key {
	case slog.LevelKey:
		a.Key = "severity"
		if a.Value.Any() == slog.LevelWarn {
			a.Value = slog.StringValue("WARNING")
		}
	case slog.MessageKey:
		a.Key = "message"
	}
	return a
}
