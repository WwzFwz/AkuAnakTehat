// Package observability holds the metrics of docs/api/metrics.md and the trace setup.
package observability

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const serviceName = "fire-processor"

var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

// Metrics is the fire-processor registry.
type Metrics struct {
	registry         *prometheus.Registry
	HTTPRequests     *prometheus.CounterVec
	HTTPDuration     *prometheus.HistogramVec
	OutboundRequests *prometheus.CounterVec
	OutboundDuration *prometheus.HistogramVec
	KafkaProduced    *prometheus.CounterVec
	KafkaConsumed    *prometheus.CounterVec
	WatermarkLag     prometheus.Gauge
	LateDetections   prometheus.Counter
	SingleDetections prometheus.Gauge
	OpenGroups       prometheus.Gauge
	LagRecords       prometheus.Gauge
	ProcessingDelay  prometheus.Gauge
	OutboxPending    prometheus.Gauge
	Fires            *prometheus.GaugeVec
}

// NewMetrics registers every metric on a private registry.
func NewMetrics() *Metrics {
	m := &Metrics{registry: prometheus.NewRegistry()}
	m.HTTPRequests = m.counterVec("bnpb_http_requests_total", "HTTP requests served.", "route", "method", "code")
	m.HTTPDuration = m.histogramVec("bnpb_http_request_duration_seconds", "HTTP request duration.", "route", "method")
	m.OutboundRequests = m.counterVec("bnpb_outbound_requests_total", "Calls to dependencies.", "dependency", "operation", "outcome")
	m.OutboundDuration = m.histogramVec("bnpb_outbound_request_duration_seconds", "Dependency call duration.", "dependency", "operation")
	m.KafkaProduced = m.counterVec("bnpb_kafka_records_produced_total", "Kafka records produced.", "topic", "outcome")
	m.KafkaConsumed = m.counterVec("bnpb_kafka_records_consumed_total", "Kafka records consumed.", "topic", "outcome")
	m.WatermarkLag = m.gauge("bnpb_fire_watermark_lag_seconds", "Feed virtual time minus the watermark, in seconds.")
	m.LateDetections = m.counter("bnpb_fire_late_detections_total", "Detections that arrived behind the watermark.")
	m.SingleDetections = m.gauge("bnpb_fire_single_detections", "Included detections not connected to any other.")
	m.OpenGroups = m.gauge("bnpb_fire_open_groups", "Groups the watermark has not closed yet.")
	m.LagRecords = m.gauge("bnpb_fire_processing_lag_records", "Raw records waiting in Kafka.")
	m.ProcessingDelay = m.gauge("bnpb_fire_processing_delay_seconds", "Wall time since the last applied record was received.")
	m.OutboxPending = m.gauge("bnpb_fire_outbox_pending", "HazardEvents stored but not yet sent to Kafka.")
	m.Fires = m.gaugeVec("bnpb_fire_events", "Fires by fire_status.", "status")
	m.registry.MustRegister(prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))
	return m
}

// Handler serves the registry in Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// Call is one finished call to a dependency.
type Call struct {
	Dependency, Operation string
	Started               time.Time
	Err                   error
}

// Outbound records one call to a dependency.
func (m *Metrics) Outbound(call Call) {
	m.OutboundRequests.WithLabelValues(call.Dependency, call.Operation, Outcome(call.Err)).Inc()
	m.OutboundDuration.WithLabelValues(call.Dependency, call.Operation).Observe(time.Since(call.Started).Seconds())
}

// Outcome is the bounded outcome label.
func Outcome(err error) string {
	if err != nil {
		return "error"
	}
	return "ok"
}

func labels() prometheus.Labels { return prometheus.Labels{"service": serviceName} }

func (m *Metrics) counterVec(name, help string, names ...string) *prometheus.CounterVec {
	vec := prometheus.NewCounterVec(prometheus.CounterOpts{Name: name, Help: help, ConstLabels: labels()}, names)
	m.registry.MustRegister(vec)
	return vec
}

func (m *Metrics) histogramVec(name, help string, names ...string) *prometheus.HistogramVec {
	opts := prometheus.HistogramOpts{Name: name, Help: help, Buckets: durationBuckets, ConstLabels: labels()}
	vec := prometheus.NewHistogramVec(opts, names)
	m.registry.MustRegister(vec)
	return vec
}

func (m *Metrics) gaugeVec(name, help string, names ...string) *prometheus.GaugeVec {
	vec := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: name, Help: help, ConstLabels: labels()}, names)
	m.registry.MustRegister(vec)
	return vec
}

func (m *Metrics) gauge(name, help string) prometheus.Gauge {
	g := prometheus.NewGauge(prometheus.GaugeOpts{Name: name, Help: help, ConstLabels: labels()})
	m.registry.MustRegister(g)
	return g
}

func (m *Metrics) counter(name, help string) prometheus.Counter {
	c := prometheus.NewCounter(prometheus.CounterOpts{Name: name, Help: help, ConstLabels: labels()})
	m.registry.MustRegister(c)
	return c
}
