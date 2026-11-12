// Package observability holds the metrics of docs/api/metrics.md for this consumer.
package observability

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const serviceName = "dashboard-updater"

var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

// routes are the only route labels; any other path is counted as "other", so a
// scanner hitting random paths cannot grow the series without bound.
var routes = map[string]bool{"/health": true, "/ready": true, "/view": true, "/metrics": true}

// Metrics is the registry of this service.
type Metrics struct {
	registry      *prometheus.Registry
	httpRequests  *prometheus.CounterVec
	httpDuration  *prometheus.HistogramVec
	kafkaConsumed *prometheus.CounterVec
}

// NewMetrics registers every metric on a private registry.
func NewMetrics() *Metrics {
	m := &Metrics{registry: prometheus.NewRegistry()}
	constant := prometheus.Labels{"service": serviceName}
	m.httpRequests = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "bnpb_http_requests_total",
		Help: "HTTP requests served.", ConstLabels: constant}, []string{"route", "method", "code"})
	m.httpDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "bnpb_http_request_duration_seconds",
		Help: "HTTP request duration.", Buckets: durationBuckets, ConstLabels: constant}, []string{"route", "method"})
	m.kafkaConsumed = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "bnpb_kafka_records_consumed_total",
		Help: "Kafka records consumed.", ConstLabels: constant}, []string{"topic", "outcome"})
	m.registry.MustRegister(m.httpRequests, m.httpDuration, m.kafkaConsumed,
		prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))
	return m
}

// Consumed counts one record of topic with outcome "ok" or "error".
func (m *Metrics) Consumed(topic, outcome string) {
	m.kafkaConsumed.WithLabelValues(topic, outcome).Inc()
}

// Wrap serves GET /metrics and records every other request of app by its route.
func (m *Metrics) Wrap(app http.Handler) http.Handler {
	exporter := promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		if r.Method == http.MethodGet && r.URL.Path == "/metrics" {
			exporter.ServeHTTP(recorder, r)
		} else {
			app.ServeHTTP(recorder, r)
		}
		route := routeOf(r.URL.Path)
		m.httpRequests.WithLabelValues(route, r.Method, strconv.Itoa(recorder.status)).Inc()
		m.httpDuration.WithLabelValues(route, r.Method).Observe(time.Since(started).Seconds())
	})
}

func routeOf(path string) string {
	if routes[path] {
		return path
	}
	return "other"
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach the real writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }
