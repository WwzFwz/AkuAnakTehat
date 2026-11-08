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

	"example.com/akuanaktehat/notifier/internal/alerts"
	"example.com/akuanaktehat/notifier/internal/application"
	"example.com/akuanaktehat/notifier/internal/config"
	"example.com/akuanaktehat/notifier/internal/consumer"
	"example.com/akuanaktehat/notifier/internal/critical"
	"example.com/akuanaktehat/notifier/internal/dedup"
	api "example.com/akuanaktehat/notifier/internal/http"
	"example.com/akuanaktehat/notifier/internal/observability"
	"example.com/akuanaktehat/notifier/internal/stream"
)

func main() {
	if run() != nil {
		os.Exit(1)
	}
}

func run() error {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "notifier")
	c, err := config.Load()
	if err != nil {
		logger.Error("invalid_config", "reason", err.Error())
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	shutdownTracing, err := observability.StartTracing(ctx)
	if err != nil {
		logger.Error("tracing_start_failed", "reason", err.Error())
		return err
	}
	defer shutdownTracing(context.Background())
	startup, cancel := context.WithTimeout(ctx, 5*time.Second)
	db, err := dedup.Open(startup, c.SQLitePath)
	var store *alerts.Store
	if err == nil {
		store, err = alerts.Open(startup, db.DB)
	}
	cancel()
	if err != nil {
		logger.Error("sqlite_start_failed")
		return err
	}
	defer db.Close()
	return assemble(ctx, parts{config: c, db: db, store: store, logger: logger, metrics: observability.NewMetrics()})
}

type parts struct {
	config  config.Config
	db      *dedup.Store
	store   *alerts.Store
	logger  *slog.Logger
	metrics *observability.Metrics
}

func assemble(ctx context.Context, p parts) error {
	hub := alerts.NewHub()
	raiser := &alerts.Raiser{Store: p.store, Hub: hub, Logger: p.logger, Now: time.Now}
	app := &application.Service{Store: p.db, Sender: &alerts.RegularSender{Raiser: raiser}}
	worker, err := consumer.New(p.config, consumer.Parts{Processor: app, Offsets: p.db, Logger: p.logger})
	if err != nil {
		p.logger.Error("kafka_config_failed")
		return err
	}
	defer worker.Close()
	criticalPath, err := critical.New(critical.Settings{Brokers: p.config.Brokers, Topic: p.config.Alerts.CriticalTopic,
		Group: p.config.Alerts.CriticalGroup, DLQ: p.config.DLQ, Raiser: raiser, Offsets: p.db, Logger: p.logger,
		Consumed: p.countCritical})
	if err != nil {
		p.logger.Error("kafka_config_failed")
		return err
	}
	defer criticalPath.Close()
	server := &http.Server{Addr: p.config.Address, Handler: p.handler(worker, hub), ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	go watchGauges(ctx, p.store, hub, p.metrics)
	p.logger.Info("consumer_started", "consumer_group", p.config.Group, "topic", p.config.Topic,
		"critical_topic", p.config.Alerts.CriticalTopic, "alerts_enabled", p.config.Alerts.PublicKeyFile != "")
	return serve(ctx, server, []func(context.Context) error{worker.Run, criticalPath.Run}, p.logger)
}

func (p parts) countCritical(outcome string, count int) {
	p.metrics.KafkaConsumed.WithLabelValues(p.config.Alerts.CriticalTopic, outcome).Add(float64(count))
}

// handler mounts the M1 routes, the alert stream, and /metrics on one instrumented mux.
func (p parts) handler(worker *consumer.Consumer, hub *alerts.Hub) http.Handler {
	verifier, err := loadVerifier(p.config.Alerts)
	if err != nil {
		// Fail closed: the alert routes answer 503, while the M1 consumer keeps running.
		p.logger.Error("jwt_key_unreadable", "detail", err.Error())
		verifier = nil
	}
	mux := http.NewServeMux()
	mux.Handle("/", api.Handler(p.db, worker, p.db))
	mux.Handle("GET /metrics", p.metrics.Handler())
	deps := stream.Deps{Store: p.store, Hub: hub, Window: p.config.Alerts.Window, Resend: p.config.Alerts.Resend,
		Heartbeat: p.config.Alerts.Heartbeat, RegularBatch: p.config.Alerts.RegularBatch, Recorder: p.metrics, Logger: p.logger, Now: time.Now}
	if verifier != nil {
		deps.Verifier = verifier
	}
	stream.Register(mux, deps)
	return p.metrics.Instrument(mux)
}

func serve(ctx context.Context, server *http.Server, workers []func(context.Context) error, logger *slog.Logger) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, len(workers)+1)
	go func() { result <- server.ListenAndServe() }()
	for _, work := range workers {
		go func() { result <- work(ctx) }()
	}
	var err error
	select {
	case <-ctx.Done():
	case err = <-result:
		if !errors.Is(err, context.Canceled) && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("consumer_stopped", "reason", "worker_or_http_failed", "detail", err.Error())
		}
	}
	cancel()
	shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	_ = server.Shutdown(shutdown)
	if errors.Is(err, context.Canceled) || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
