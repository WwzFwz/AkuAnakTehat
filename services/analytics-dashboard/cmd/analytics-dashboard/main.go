package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"example.com/akuanaktehat/analytics-dashboard/internal/aggregator"
	"example.com/akuanaktehat/analytics-dashboard/internal/config"
	httpapi "example.com/akuanaktehat/analytics-dashboard/internal/http"
	"example.com/akuanaktehat/analytics-dashboard/internal/observability"
)

func main() {
	logger := observability.Logger()
	if err := run(logger); err != nil {
		logger.Error("service_failed", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	stopTracing, err := observability.StartTracing(context.Background())
	if err != nil {
		return err
	}
	defer shutdownTracing(stopTracing, logger)
	server := &http.Server{
		Addr: cfg.Addr, Handler: handler(cfg, logger),
		ReadHeaderTimeout: 2 * time.Second, WriteTimeout: cfg.Timeout + 5*time.Second, IdleTimeout: 60 * time.Second,
	}
	return serve(server, logger)
}

func handler(cfg config.Config, logger *slog.Logger) http.Handler {
	metrics := observability.NewMetrics()
	transport := observability.Transport{Base: http.DefaultTransport, Metrics: metrics, Dependency: "aggregator"}
	reader := aggregator.New(cfg.AggregatorURL, cfg.AnalyticsKey, &http.Client{Timeout: cfg.Timeout, Transport: transport})
	routes := observability.WithServiceRoutes(metrics, httpapi.New(reader, time.Now, logger))
	return observability.Middleware(logger, metrics, routes)
}

func serve(server *http.Server, logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errs := make(chan error, 1)
	go func() { errs <- server.ListenAndServe() }()
	logger.Info("service_started", "address", server.Addr)
	select {
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

func shutdownTracing(stop func(context.Context) error, logger *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := stop(ctx); err != nil {
		logger.Warn("tracing_shutdown_failed", "error", err)
	}
}
