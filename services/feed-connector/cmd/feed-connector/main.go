// Command feed-connector reads the Feed Satelit SSE stream and writes every event to
// bnpb.satellite.raw.v1, resuming from the last offset committed in Kafka.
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

	"golang.org/x/net/http2"

	"example.com/akuanaktehat/feed-connector/internal/config"
	"example.com/akuanaktehat/feed-connector/internal/feed"
	"example.com/akuanaktehat/feed-connector/internal/health"
	"example.com/akuanaktehat/feed-connector/internal/httpapi"
	"example.com/akuanaktehat/feed-connector/internal/kafka"
	"example.com/akuanaktehat/feed-connector/internal/observability"
	"example.com/akuanaktehat/feed-connector/internal/pump"
	"example.com/akuanaktehat/feed-connector/internal/relay"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "feed-connector")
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
	publisher, err := kafka.New(kafka.Options{Brokers: cfg.Brokers, Topic: cfg.Topic, TransactionalID: cfg.TransactionalID,
		StartOffset: cfg.StartOffset, TraceParent: observability.TraceParent})
	if err != nil {
		return err
	}
	defer publisher.Close()
	httpClient, err := streamingClient()
	if err != nil {
		return err
	}
	client := &feed.Client{BaseURL: cfg.FeedURL, Token: cfg.FeedToken, HTTP: httpClient, Observe: logOutbound(logger, metrics)}
	server := &http.Server{Addr: cfg.HTTPAddr, ReadHeaderTimeout: 2 * time.Second,
		Handler: httpapi.Handler(publisher, metrics.Handler(), httpapi.Traffic{Requests: metrics.HTTPRequests, Duration: metrics.HTTPDuration})}
	go watchSession(ctx, client, cfg.SessionInterval, metrics)
	statusSender, err := kafka.NewStatusSender(cfg.Brokers, cfg.IngestTopic)
	if err != nil {
		return err
	}
	defer statusSender.Close()
	tracker := health.NewTracker(time.Now, health.Limits{StaleAfter: cfg.StaleAfter, DownAfter: cfg.DownAfter})
	reporter := &health.Reporter{Tracker: tracker, Sender: statusSender, Interval: cfg.StatusInterval, Check: 5 * time.Second,
		Now: time.Now, Logger: logger}
	go func() { _ = reporter.Run(ctx) }()
	parts := components{cfg: cfg, client: client, publisher: publisher, metrics: metrics, logger: logger, health: tracker}
	return serve(ctx, server, parts.relay(), logger)
}

// components are the assembled adapters the relay is built from.
type components struct {
	cfg       config.Config
	client    *feed.Client
	publisher *kafka.Publisher
	metrics   *observability.Metrics
	logger    *slog.Logger
	health    *health.Tracker
}

func (c components) relay() *relay.Relay {
	cfg, client, publisher, metrics, logger := c.cfg, c.client, c.publisher, c.metrics, c.logger
	return &relay.Relay{
		Source:    &pump.Source{Opener: client, MaxLine: 1 << 20, Buffer: 4 * cfg.BatchSize, Now: time.Now},
		Publisher: tracedPublisher{Publisher: publisher, topic: cfg.Topic, metrics: metrics, logger: logger},
		Settings:  relay.Settings{BatchSize: cfg.BatchSize, FlushInterval: cfg.FlushInterval, IdleTimeout: cfg.IdleTimeout},
		Backoff:   &relay.Backoff{Min: cfg.BackoffMin, Max: cfg.BackoffMax, Jitter: rand.Float64},
		Recorder:  recorder{metrics: metrics, health: c.health},
		Logger:    logger,
	}
}

// streamingClient has no overall timeout because the stream stays open; the relay's
// idle timer closes a silent connection instead. The feed answers in HTTP/2, so the
// transport pings idle connections: after a network cut a dead connection is dropped
// within ReadIdleTimeout+PingTimeout instead of being reused until headers time out.
func streamingClient() (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 15 * time.Second
	transport.MaxConnsPerHost = 2
	h2, err := http2.ConfigureTransports(transport)
	if err != nil {
		return nil, err
	}
	h2.ReadIdleTimeout, h2.PingTimeout = 10*time.Second, 5*time.Second
	return &http.Client{Transport: transport}, nil
}

func serve(ctx context.Context, server *http.Server, worker *relay.Relay, logger *slog.Logger) error {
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
