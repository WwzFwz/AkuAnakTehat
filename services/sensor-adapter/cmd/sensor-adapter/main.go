// Command sensor-adapter isolates Sensor Pantai behind a circuit breaker and contract
// validation, and sends critical events straight to the Notifier topic.
package main

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"example.com/akuanaktehat/sensor-adapter/internal/breaker"
	"example.com/akuanaktehat/sensor-adapter/internal/config"
	"example.com/akuanaktehat/sensor-adapter/internal/cursor"
	"example.com/akuanaktehat/sensor-adapter/internal/freshness"
	"example.com/akuanaktehat/sensor-adapter/internal/httpapi"
	"example.com/akuanaktehat/sensor-adapter/internal/kafka"
	"example.com/akuanaktehat/sensor-adapter/internal/observability"
	"example.com/akuanaktehat/sensor-adapter/internal/poller"
	"example.com/akuanaktehat/sensor-adapter/internal/sensor"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "sensor-adapter")
	if err := run(logger); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("stopped", "reason", err.Error())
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
	shutdownTracing, err := observability.StartTracing(ctx)
	if err != nil {
		return err
	}
	defer shutdownTracing(context.Background())
	metrics := observability.NewMetrics()
	publisher, err := kafka.New(kafka.Options{Brokers: cfg.Brokers, TraceParent: observability.TraceParent,
		Topics: kafka.Topics{Critical: cfg.CriticalTopic, Ingest: cfg.IngestTopic}, Observe: observeKafka(metrics, cfg.CriticalTopic, logger)})
	if err != nil {
		return err
	}
	defer publisher.Close()
	worker := wiring{cfg: cfg, publisher: publisher, metrics: metrics, logger: logger}.poller()
	server := &http.Server{Addr: cfg.HTTPAddr, ReadHeaderTimeout: 2 * time.Second, Handler: httpapi.Handler(httpapi.Deps{
		Kafka: publisher, Metrics: metrics.Handler(), Requests: metrics.HTTPRequests, Duration: metrics.HTTPDuration,
		Status: func() any { return statusOf(worker) }})}
	return serve(ctx, server, worker, logger)
}

// wiring holds the adapters the poller is built from.
type wiring struct {
	cfg       config.Config
	publisher *kafka.Publisher
	metrics   *observability.Metrics
	logger    *slog.Logger
}

func (w wiring) poller() *poller.Poller {
	cfg, publisher, metrics, logger := w.cfg, w.publisher, w.metrics, w.logger
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxConnsPerHost, transport.MaxIdleConnsPerHost = 1, 1
	client := &sensor.Client{BaseURL: cfg.SensorURL, Token: cfg.SensorToken, Timeout: cfg.RequestTimeout,
		HTTP: &http.Client{Transport: transport}, Observe: logOutbound(metrics, logger)}
	return &poller.Poller{
		Sensor: client, Publisher: publisher, Cursor: cursor.File{Path: cfg.CursorPath}, Limits: cfg.Limits, Now: time.Now,
		Breaker: breaker.New(breaker.Settings{FailureThreshold: cfg.FailureThreshold, OpenMin: cfg.OpenMin, OpenMax: cfg.OpenMax,
			Jitter: rand.Float64, Now: time.Now}),
		Fresh:    freshness.New(cfg.StaleAfter, time.Now),
		Recorder: recorder{metrics: metrics},
		Tracer:   observability.Tracer{},
		Logger:   logger,
		Settings: poller.Settings{Interval: cfg.Interval, MinGap: cfg.MinGap, PageSize: cfg.PageSize,
			StationRefresh: cfg.StationRefresh, StatusInterval: cfg.StatusInterval, KafkaBackoff: time.Second},
	}
}

func serve(ctx context.Context, server *http.Server, worker *poller.Poller, logger *slog.Logger) error {
	result := make(chan error, 2)
	go func() { result <- server.ListenAndServe() }()
	go func() { result <- worker.Run(ctx) }()
	logger.Info("started", "addr", server.Addr)
	var err error
	select {
	case <-ctx.Done():
	case err = <-result:
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
