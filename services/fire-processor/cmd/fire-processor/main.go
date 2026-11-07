// Command fire-processor forms wildfires from the raw satellite topic and sends them
// to the Aggregator as canonical HazardEvents.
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

	"example.com/akuanaktehat/fire-processor/internal/config"
	"example.com/akuanaktehat/fire-processor/internal/fire"
	"example.com/akuanaktehat/fire-processor/internal/httpapi"
	"example.com/akuanaktehat/fire-processor/internal/observability"
	"example.com/akuanaktehat/fire-processor/internal/processor"
	"example.com/akuanaktehat/fire-processor/internal/publish"
	"example.com/akuanaktehat/fire-processor/internal/source"
	"example.com/akuanaktehat/fire-processor/internal/store"
	"example.com/akuanaktehat/fire-processor/reference"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "fire-processor")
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
	db, err := store.Open(ctx, cfg.SQLitePath)
	if err != nil {
		return err
	}
	defer db.Close()
	return assemble(ctx, app{cfg: cfg, db: db, metrics: observability.NewMetrics(), logger: logger})
}

type app struct {
	cfg     config.Config
	db      *store.Store
	metrics *observability.Metrics
	logger  *slog.Logger
}

func assemble(ctx context.Context, a app) error {
	snapshot, position, err := a.db.Restore(ctx, a.cfg.LatenessMinutes())
	if err != nil {
		return err
	}
	provinces, err := reference.Load()
	if err != nil {
		return err
	}
	engine := fire.NewEngine(snapshot, a.db, provinces)
	reader, err := source.New(source.Options{Brokers: a.cfg.Brokers, Topic: a.cfg.SourceTopic,
		Offset: position.KafkaOffset, MaxBatch: a.cfg.BatchSize})
	if err != nil {
		return err
	}
	defer reader.Close()
	relay, err := publish.NewRelay(a.cfg.Brokers, a.cfg.IngestTopic)
	if err != nil {
		return err
	}
	defer relay.Close()
	relay.Outbox, relay.Logger = a.db, a.logger
	relay.Recorder = produced{topic: a.cfg.IngestTopic, metrics: a.metrics, logger: a.logger}
	worker := &processor.Processor{Engine: engine, Saver: a.db, Wake: relay.Wake, Position: position,
		Fetcher:  countingFetcher{Fetcher: reader, topic: a.cfg.SourceTopic, metrics: a.metrics},
		Recorder: progress{engine: engine, metrics: a.metrics, logger: a.logger}}
	a.logger.Info("restored", "kafka_offset", position.KafkaOffset, "feed_offset", position.FeedOffset,
		"open_groups", engine.OpenGroups(), "watermark_minute", engine.Watermark())
	return a.serve(ctx, worker, relay, reader)
}

func (a app) serve(ctx context.Context, worker *processor.Processor, relay *publish.Relay, reader *source.Source) error {
	server := &http.Server{Addr: a.cfg.HTTPAddr, ReadHeaderTimeout: 2 * time.Second, Handler: httpapi.Handler(httpapi.Deps{
		Ready: []httpapi.Pinger{a.db, reader}, Metrics: a.metrics.Handler(), Requests: a.metrics.HTTPRequests,
		Duration: a.metrics.HTTPDuration, Stats: func(ctx context.Context) (any, error) { return a.db.ReadStats(ctx) }})}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go refreshStats(ctx, a.db, a.cfg.StatsInterval, a.metrics)
	result := make(chan error, 3)
	go func() { result <- server.ListenAndServe() }()
	go func() { result <- worker.Run(ctx) }()
	go func() { result <- relay.Run(ctx) }()
	var err error
	select {
	case <-ctx.Done():
	case err = <-result:
	}
	cancel()
	shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	_ = server.Shutdown(shutdown)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
