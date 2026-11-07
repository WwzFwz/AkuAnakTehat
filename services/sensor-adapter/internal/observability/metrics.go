// Package observability holds the metrics of docs/api/metrics.md and the trace setup.
package observability

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const serviceName = "sensor-adapter"

var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

// Metrics is the sensor-adapter registry.
type Metrics struct {
	registry         *prometheus.Registry
	HTTPRequests     *prometheus.CounterVec
	HTTPDuration     *prometheus.HistogramVec
	OutboundRequests *prometheus.CounterVec
	OutboundDuration *prometheus.HistogramVec
	KafkaProduced    *prometheus.CounterVec
	BreakerState     prometheus.Gauge
	SensorRequests   *prometheus.CounterVec
	Violations       *prometheus.CounterVec
	DataAge          prometheus.Gauge
	CriticalSent     prometheus.Counter
}

// NewMetrics registers every metric on a private registry.
func NewMetrics() *Metrics {
	m := &Metrics{registry: prometheus.NewRegistry()}
	m.HTTPRequests = m.counterVec("bnpb_http_requests_total", "HTTP requests served.", "route", "method", "code")
	m.HTTPDuration = m.histogramVec("bnpb_http_request_duration_seconds", "HTTP request duration.", "route", "method")
	m.OutboundRequests = m.counterVec("bnpb_outbound_requests_total", "Calls to dependencies.", "dependency", "operation", "outcome")
	m.OutboundDuration = m.histogramVec("bnpb_outbound_request_duration_seconds", "Dependency call duration.", "dependency", "operation")
	m.KafkaProduced = m.counterVec("bnpb_kafka_records_produced_total", "Kafka records produced.", "topic", "outcome")
	m.BreakerState = m.gauge("bnpb_sensor_breaker_state", "0 closed, 1 half open, 2 open.")
	m.SensorRequests = m.counterVec("bnpb_sensor_requests_total", "Sensor requests by outcome.", "outcome")
	m.Violations = m.counterVec("bnpb_sensor_violations_total", "Items set aside by contract reason.", "reason")
	m.DataAge = m.gauge("bnpb_sensor_data_age_seconds", "Seconds since fresh sensor data last arrived.")
	m.CriticalSent = m.counter("bnpb_sensor_critical_published_total", "Critical events acknowledged by Kafka.")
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
