// Package observability holds the Notifier metrics of docs/api/metrics.md.
package observability

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const serviceName = "notifier"

var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

// Metrics is the Notifier registry.
type Metrics struct {
	registry      *prometheus.Registry
	HTTPRequests  *prometheus.CounterVec
	HTTPDuration  *prometheus.HistogramVec
	KafkaConsumed *prometheus.CounterVec
	Delivery      *prometheus.HistogramVec
	Delivered     *prometheus.CounterVec
	Pending       prometheus.Gauge
	Streams       prometheus.Gauge
}

// NewMetrics registers every metric on a private registry.
func NewMetrics() *Metrics {
	m := &Metrics{registry: prometheus.NewRegistry()}
	constant := prometheus.Labels{"service": serviceName}
	m.HTTPRequests = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "bnpb_http_requests_total", Help: "HTTP requests served.",
		ConstLabels: constant}, []string{"route", "method", "code"})
	m.HTTPDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "bnpb_http_request_duration_seconds",
		Help: "HTTP request duration.", Buckets: durationBuckets, ConstLabels: constant}, []string{"route", "method"})
	m.KafkaConsumed = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "bnpb_kafka_records_consumed_total",
		Help: "Kafka records consumed.", ConstLabels: constant}, []string{"topic", "outcome"})
	m.Delivery = prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "bnpb_alert_delivery_seconds",
		Help: "From received_at to the first receipt.", Buckets: durationBuckets, ConstLabels: constant}, []string{"path"})
	m.Delivered = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "bnpb_alerts_delivered_total",
		Help: "Alerts with a first receipt.", ConstLabels: constant}, []string{"path"})
	m.Pending = prometheus.NewGauge(prometheus.GaugeOpts{Name: "bnpb_alerts_pending_receipt", Help: "Alerts no device confirmed.",
		ConstLabels: constant})
	m.Streams = prometheus.NewGauge(prometheus.GaugeOpts{Name: "bnpb_alert_streams", Help: "Open alert streams.", ConstLabels: constant})
	m.registry.MustRegister(m.HTTPRequests, m.HTTPDuration, m.KafkaConsumed, m.Delivery, m.Delivered, m.Pending, m.Streams,
		prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))
	return m
}

// Handler serves the registry in Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// RecordDelivery counts a first receipt and its latency.
func (m *Metrics) RecordDelivery(path string, latency time.Duration) {
	m.Delivery.WithLabelValues(path).Observe(latency.Seconds())
	m.Delivered.WithLabelValues(path).Inc()
}

// Instrument wraps a mux and records every request by its matched pattern, so the
// route label stays bounded.
func (m *Metrics) Instrument(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		_, pattern := mux.Handler(r)
		ctx, span := StartSpan(ExtractHTTP(r.Context(), r.Header), "HTTP "+pattern)
		defer span.End()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		mux.ServeHTTP(recorder, r.WithContext(ctx))
		m.HTTPRequests.WithLabelValues(pattern, r.Method, strconv.Itoa(recorder.status)).Inc()
		m.HTTPDuration.WithLabelValues(pattern, r.Method).Observe(time.Since(started).Seconds())
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach Flush and deadlines of the real writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }
