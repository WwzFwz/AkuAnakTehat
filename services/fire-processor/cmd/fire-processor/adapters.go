package main

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"example.com/akuanaktehat/fire-processor/internal/fire"
	"example.com/akuanaktehat/fire-processor/internal/observability"
	"example.com/akuanaktehat/fire-processor/internal/processor"
	"example.com/akuanaktehat/fire-processor/internal/store"
)

// progress turns processor notifications into metrics. It runs on the processor
// goroutine, the only one that touches the engine.
type progress struct {
	engine  *fire.Engine
	metrics *observability.Metrics
	logger  *slog.Logger
}

func (p progress) Applied(batch processor.Batch, lagRecords int64, last time.Time) {
	p.metrics.LateDetections.Add(float64(batch.Changes.LateDetections))
	p.metrics.LagRecords.Set(float64(max(0, lagRecords)))
	p.metrics.OpenGroups.Set(float64(p.engine.OpenGroups()))
	if !last.IsZero() {
		p.metrics.ProcessingDelay.Set(time.Since(last).Seconds())
	}
	clock := batch.Changes.Clock
	if clock.HeartbeatSecond > 0 && clock.Watermark > 0 {
		p.metrics.WatermarkLag.Set(float64(clock.HeartbeatSecond - clock.Watermark*60))
	}
	if len(batch.Changes.Outgoing) > 0 || batch.Changes.LateDetections > 0 {
		p.logger.Info("batch_applied", "kafka_offset", batch.Position.KafkaOffset, "feed_offset", batch.Position.FeedOffset,
			"hazard_events", len(batch.Changes.Outgoing), "late_detections", batch.Changes.LateDetections,
			"correlation_id", firstCorrelation(batch))
	}
}

func (p progress) Invalid() {
	p.metrics.KafkaConsumed.WithLabelValues("bnpb.satellite.raw.v1", "error").Inc()
}

func firstCorrelation(batch processor.Batch) string {
	for _, o := range batch.Changes.Outgoing {
		if o.Trigger.CorrelationID != "" {
			return o.Trigger.CorrelationID
		}
	}
	return ""
}

// countingFetcher counts consumed records and opens one consume span per batch,
// continuing the trace of the first record.
type countingFetcher struct {
	processor.Fetcher
	topic   string
	metrics *observability.Metrics
}

func (c countingFetcher) Fetch(ctx context.Context) (processor.Fetched, error) {
	fetched, err := c.Fetcher.Fetch(ctx)
	if err != nil || len(fetched.Records) == 0 {
		return fetched, err
	}
	c.metrics.KafkaConsumed.WithLabelValues(c.topic, "ok").Add(float64(len(fetched.Records)))
	first := fetched.Records[0]
	spanCtx, span := observability.StartSpan(observability.WithTraceParent(ctx, first.Trigger.TraceParent), "kafka.consume "+c.topic,
		attribute.String("bnpb.correlation_id", first.Trigger.CorrelationID), attribute.String("bnpb.source", "SATELIT"),
		attribute.Int("bnpb.records", len(fetched.Records)))
	defer span.End()
	// The HazardEvents of this batch continue from the batch span, so a trace runs from
	// feed-connector through fire-processor to the Aggregator.
	if parent := observability.TraceParent(spanCtx); parent != "" {
		for i := range fetched.Records {
			fetched.Records[i].Trigger.TraceParent = parent
		}
	}
	return fetched, nil
}

// produced counts outbox deliveries.
type produced struct {
	topic   string
	metrics *observability.Metrics
	logger  *slog.Logger
}

func (p produced) Produced(count int, err error, started time.Time) {
	p.metrics.KafkaProduced.WithLabelValues(p.topic, observability.Outcome(err)).Add(float64(count))
	p.metrics.Outbound(observability.Call{Dependency: "kafka", Operation: "produce", Started: started, Err: err})
	if err != nil || time.Since(started) >= 100*time.Millisecond {
		p.logger.Info("outbound_call", "dependency", "kafka", "operation", "produce", "outcome", observability.Outcome(err),
			"latency_ms", time.Since(started).Milliseconds(), "correlation_id", "fire-processor-outbox")
	}
}

// refreshStats copies stored counts into gauges on a timer, away from the hot path.
func refreshStats(ctx context.Context, db *store.Store, interval time.Duration, metrics *observability.Metrics) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		stats, err := db.ReadStats(ctx)
		if err == nil {
			metrics.SingleDetections.Set(float64(stats.SingleDetections))
			metrics.OutboxPending.Set(float64(stats.OutboxPending))
			for status, n := range stats.Fires {
				metrics.Fires.WithLabelValues(status).Set(float64(n))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
