package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/soroushneyestani/opentelemetry-trace-demo/internal/demo"
	"github.com/soroushneyestani/opentelemetry-trace-demo/internal/telemetry"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		logger.Error("invalid service configuration", "event", "app_start_failed", "reason", err.Error())
		os.Exit(1)
	}
	if cfg.traces.Mode == "otlp" {
		if err := discardOTLPFallbacks(os.Environ(), os.Unsetenv); err != nil {
			logger.Error("could not isolate the exporter environment", "event", "app_start_failed")
			os.Exit(1)
		}
		telemetry.ConfigureErrorLogging(logger)
	}
	if err := run(ctx, cfg, logger); err != nil {
		logger.Error("service stopped with an error", "event", "app_failed", "reason", err.Error())
		os.Exit(1)
	}
	logger.Info("service stopped", "event", "app_stopped")
}

func run(ctx context.Context, cfg config, logger *slog.Logger) error {
	startup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	store, err := demo.Open(startup)
	if err != nil {
		return errors.New("could not initialize the SQLite fixture")
	}
	defer store.Close()
	version, err := store.Version(startup)
	if err != nil {
		return errors.New("could not read the SQLite version")
	}

	traces, err := telemetry.New(startup, cfg.traces, logger)
	if err != nil {
		return err
	}
	defer func() {
		shutdown, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		if err := traces.Shutdown(shutdown); err != nil {
			logger.Warn("trace shutdown did not finish within its budget", "event", "trace_shutdown_failed")
		}
	}()
	cancel()

	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(ctx, "tcp", cfg.listen)
	if err != nil {
		return errors.New("could not bind the configured HTTP address")
	}
	defer listener.Close()

	server := &http.Server{
		Handler:           demo.NewHandler(store, traces.Provider, logger, cfg.dbTimeout),
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      8 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	logger.Info("service started", "event", "app_started", "address", listener.Addr().String(),
		"trace_mode", cfg.traces.Mode, "sqlite_version", version)
	return serve(ctx, server, listener)
}

func serve(ctx context.Context, server *http.Server, listener net.Listener) error {
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	select {
	case err := <-finished:
		if !errors.Is(err, http.ErrServerClosed) {
			return errors.New("HTTP server failed")
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return errors.New("HTTP shutdown did not finish within its budget")
		}
		if err := <-finished; !errors.Is(err, http.ErrServerClosed) {
			return errors.New("HTTP server did not stop gracefully")
		}
	}
	return nil
}
