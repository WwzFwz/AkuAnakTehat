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
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "analytics-dashboard")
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
	reader := aggregator.New(cfg.AggregatorURL, cfg.AnalyticsKey, cfg.Timeout)
	server := &http.Server{
		Addr: cfg.Addr, Handler: httpapi.New(reader, time.Now, logger),
		ReadHeaderTimeout: 2 * time.Second, WriteTimeout: cfg.Timeout + 5*time.Second, IdleTimeout: 60 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errs := make(chan error, 1)
	go func() { errs <- server.ListenAndServe() }()
	logger.Info("service_started", "address", cfg.Addr)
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
