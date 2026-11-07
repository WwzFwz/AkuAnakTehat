package observability

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"github.com/jackc/pgx/v5"
	"github.com/twmb/franz-go/pkg/kgo"
	"log/slog"
	"time"
)

type outboundID struct{}
type queryStart struct{}

func WithID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, outboundID{}, id)
}
func ID(ctx context.Context) string { id, _ := ctx.Value(outboundID{}).(string); return id }
func RequestID(ctx context.Context) string {
	if id := ID(ctx); id != "" {
		return id
	}
	id, _ := hazard.UUID()
	return id
}

// defaultMetrics lets low-level hooks such as the pgx tracer record metrics
// without every caller passing the registry around.
var defaultMetrics *Metrics

// UseMetrics makes Outbound record into m.
func UseMetrics(m *Metrics) { defaultMetrics = m }

// SlowCall is the latency from which a storage or broker call is logged even when it
// succeeds. Below it, such calls are only counted in metrics: with three shards a
// single poll issues dozens of statements, and logging each one buried every other line.
const SlowCall = 100 * time.Millisecond

// quietDependencies are logged only when a call fails or is slow.
var quietDependencies = map[string]bool{"postgres": true, "kafka": true}

func Outbound(ctx context.Context, dependency, operation string, started time.Time, err error) {
	elapsed := time.Since(started)
	if err != nil || elapsed >= SlowCall || !quietDependencies[dependency] {
		slog.Info("outbound_call", "dependency", dependency, "operation", operation, "correlation_id", RequestID(ctx),
			"trace_id", TraceID(ctx), "latency_ms", float64(elapsed.Microseconds())/1000, "ok", err == nil)
	}
	if defaultMetrics == nil {
		return
	}
	outcome := "ok"
	if err != nil {
		outcome = "error"
	}
	defaultMetrics.OutboundRequests.WithLabelValues(dependency, operation, outcome).Inc()
	defaultMetrics.OutboundDuration.WithLabelValues(dependency, operation).Observe(elapsed.Seconds())
}

type PostgresTracer struct{}

func (PostgresTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	ctx = WithID(ctx, RequestID(ctx))
	return context.WithValue(ctx, queryStart{}, time.Now())
}
func (PostgresTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	start, _ := ctx.Value(queryStart{}).(time.Time)
	Outbound(ctx, "postgres", "query", start, data.Err)
}

// Protocol requests may aggregate records or be heartbeats. Give these their own
// operation ID; per-record publish logs retain the ingest correlation ID.
type KafkaHook struct{}

// OnBrokerE2E logs failed or slow broker requests only; heartbeats and fetches run
// many times a second per client and are counted in metrics instead.
func (KafkaHook) OnBrokerE2E(_ kgo.BrokerMetadata, key int16, e kgo.BrokerE2E) {
	elapsed := e.DurationE2E()
	if e.Err() != nil || elapsed >= SlowCall {
		slog.Info("outbound_call", "dependency", "kafka", "api_key", key, "correlation_id", RequestID(context.Background()),
			"latency_ms", float64(elapsed.Microseconds())/1000, "ok", e.Err() == nil)
	}
	if defaultMetrics != nil {
		outcome := "ok"
		if e.Err() != nil {
			outcome = "error"
		}
		defaultMetrics.OutboundRequests.WithLabelValues("kafka", kafkaOperation(key), outcome).Inc()
		defaultMetrics.OutboundDuration.WithLabelValues("kafka", kafkaOperation(key)).Observe(elapsed.Seconds())
	}
}

// kafkaOperation names the common request types; the rest share one label value
// so the metric keeps a small, fixed set of series.
func kafkaOperation(key int16) string {
	switch key {
	case 0:
		return "produce"
	case 1:
		return "fetch"
	case 12:
		return "heartbeat"
	case 24, 26:
		return "transaction"
	}
	return "other"
}
