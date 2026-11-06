package main

import (
	"context"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/config"
	"example.com/akuanaktehat/aggregator/internal/observability"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "aggregator")
	slog.SetDefault(logger)
	if err := run(logger); err != nil {
		logger.Error("aggregator_stopped", "reason", err.Error())
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stopTracing, err := observability.StartTracing(ctx, "aggregator")
	if err != nil {
		return err
	}
	defer flushTraces(stopTracing)
	app, err := assemble(cfg, logger)
	if err != nil {
		return err
	}
	defer app.close()
	roles := app.startRoles(ctx)
	serveErr := serveUntilStopped(ctx, cfg, app)
	stop()
	roles.Wait()
	return serveErr
}

// serveUntilStopped serves HTTP until a signal arrives, then drains: /ready fails
// first, the load balancer stops routing, and only then are connections closed.
// This is what lets a rolling update finish without failed requests.
func serveUntilStopped(ctx context.Context, cfg config.Config, app *application) error {
	server := &http.Server{Addr: cfg.Addr, Handler: app.handler(), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 3 * time.Minute, IdleTimeout: 60 * time.Second}
	exited := make(chan error, 1)
	go func() { exited <- server.ListenAndServe() }()
	app.logger.Info("aggregator_started", "address", cfg.Addr, "instance", cfg.InstanceID)
	select {
	case <-ctx.Done():
	case err := <-exited:
		return err
	}
	app.readiness.Drain()
	app.logger.Info("aggregator_draining", "drain", cfg.ShutdownDrain.String())
	time.Sleep(cfg.ShutdownDrain)
	shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		_ = server.Close()
	}
	if err := <-exited; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func flushTraces(stopTracing func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = stopTracing(ctx)
}
