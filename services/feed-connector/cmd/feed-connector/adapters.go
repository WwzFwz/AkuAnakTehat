package main

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"example.com/akuanaktehat/feed-connector/internal/feed"
	"example.com/akuanaktehat/feed-connector/internal/health"
	"example.com/akuanaktehat/feed-connector/internal/kafka"
	"example.com/akuanaktehat/feed-connector/internal/observability"
	"example.com/akuanaktehat/feed-connector/internal/relay"
)

// recorder turns relay notifications into metrics and feed health.
type recorder struct {
	metrics *observability.Metrics
	health  *health.Tracker
}

func (r recorder) Published(lastOffset int64, _ int) {
	r.metrics.FeedOffset.Set(float64(lastOffset))
	r.health.Delivered()
}

func (r recorder) Reconnected(reason string) {
	r.metrics.Reconnects.WithLabelValues(reason).Inc()
	r.health.Failed(reason)
}

func (r recorder) Gap() { r.metrics.Gaps.Inc() }

// tracedPublisher wraps each batch in a kafka.produce span and counts records.
type tracedPublisher struct {
	*kafka.Publisher
	topic   string
	metrics *observability.Metrics
	logger  *slog.Logger
}

func (p tracedPublisher) Publish(ctx context.Context, events []relay.Event) error {
	started := time.Now()
	ctx, span := observability.StartSpan(ctx, "kafka.produce "+p.topic,
		attribute.String("bnpb.source", "SATELIT"), attribute.Int64("bnpb.feed_offset", events[0].Offset))
	defer span.End()
	err := p.Publisher.Publish(ctx, events)
	outcome := observability.Outcome(err)
	p.metrics.KafkaProduced.WithLabelValues(p.topic, outcome).Add(float64(len(events)))
	p.metrics.Outbound(observability.Call{Dependency: "kafka", Operation: "produce", Started: started, Err: err})
	if err != nil {
		span.SetStatus(codes.Error, "publish failed")
		p.logger.Warn("outbound_call", "dependency", "kafka", "operation", "produce", "outcome", outcome,
			"latency_ms", time.Since(started).Milliseconds(), "correlation_id", "feed-"+strconv.FormatInt(events[0].Offset, 10))
	}
	return err
}

// watchSession refreshes bnpb_feed_latest_offset so the dashboard shows how far the
// connector trails the feed.
func watchSession(ctx context.Context, client *feed.Client, interval time.Duration, metrics *observability.Metrics) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		session, err := client.ReadSession(callCtx)
		cancel()
		if err == nil {
			metrics.FeedLatest.Set(float64(session.LatestOffset))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// logOutbound writes every feed call as outbound_call, as docs/api/metrics.md asks.
func logOutbound(logger *slog.Logger, metrics *observability.Metrics) func(string, time.Time, error) {
	return func(operation string, started time.Time, err error) {
		metrics.Outbound(observability.Call{Dependency: "feed", Operation: operation, Started: started, Err: err})
		attrs := []any{"dependency", "feed", "operation", operation, "outcome", observability.Outcome(err),
			"latency_ms", time.Since(started).Milliseconds(), "correlation_id", "feed-connector-" + operation}
		if err != nil {
			attrs = append(attrs, "detail", err.Error())
		}
		logger.Info("outbound_call", attrs...)
	}
}
