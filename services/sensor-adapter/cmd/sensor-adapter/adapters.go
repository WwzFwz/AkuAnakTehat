package main

import (
	"log/slog"
	"time"

	"example.com/akuanaktehat/sensor-adapter/internal/breaker"
	"example.com/akuanaktehat/sensor-adapter/internal/observability"
	"example.com/akuanaktehat/sensor-adapter/internal/poller"
)

// recorder turns poller notifications into metrics.
type recorder struct{ metrics *observability.Metrics }

func (r recorder) Request(outcome string)  { r.metrics.SensorRequests.WithLabelValues(outcome).Inc() }
func (r recorder) Violation(reason string) { r.metrics.Violations.WithLabelValues(reason).Inc() }
func (r recorder) Status(state breaker.State, dataAge time.Duration) {
	r.metrics.BreakerState.Set(float64(state))
	r.metrics.DataAge.Set(dataAge.Seconds())
}

// logOutbound writes every sensor call as outbound_call with its latency.
func logOutbound(metrics *observability.Metrics, logger *slog.Logger) func(string, time.Time, error) {
	return func(operation string, started time.Time, err error) {
		metrics.Outbound(observability.Call{Dependency: "sensor", Operation: operation, Started: started, Err: err})
		attrs := []any{"dependency", "sensor", "operation", operation, "outcome", observability.Outcome(err),
			"latency_ms", time.Since(started).Milliseconds(), "correlation_id", "sensor-adapter-" + operation}
		if err != nil {
			attrs = append(attrs, "detail", err.Error())
		}
		logger.Info("outbound_call", attrs...)
	}
}

func observeKafka(metrics *observability.Metrics, criticalTopic string, logger *slog.Logger) func(string, int, time.Time, error) {
	return func(topic string, count int, started time.Time, err error) {
		metrics.KafkaProduced.WithLabelValues(topic, observability.Outcome(err)).Add(float64(count))
		metrics.Outbound(observability.Call{Dependency: "kafka", Operation: "produce", Started: started, Err: err})
		if topic == criticalTopic && err == nil {
			metrics.CriticalSent.Add(float64(count))
		}
		if err != nil || time.Since(started) >= 100*time.Millisecond {
			logger.Info("outbound_call", "dependency", "kafka", "operation", "produce", "topic", topic,
				"outcome", observability.Outcome(err), "latency_ms", time.Since(started).Milliseconds(),
				"correlation_id", "sensor-adapter-produce")
		}
	}
}

// statusOf is the /status body: breaker state and data freshness, answered from
// memory so a client never waits on the sensor.
func statusOf(worker *poller.Poller) any {
	snapshot := worker.Breaker.Read()
	return map[string]any{
		"breaker":            snapshot.State.Name(),
		"breaker_open_until": snapshot.OpenUntil,
		"consecutive_errors": snapshot.Failures,
		"source":             worker.Fresh.Status(snapshot.State != breaker.Closed),
	}
}

var _ poller.Recorder = recorder{}
