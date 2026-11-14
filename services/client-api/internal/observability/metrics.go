package observability

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const serviceName = "client-api"

// unmatchedRoute labels requests no route accepted, so a scan of random paths
// cannot grow the number of series.
const unmatchedRoute = "unmatched"

var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

// Metrics holds the Client API metrics of docs/api/metrics.md on a private registry,
// so tests can create many.
type Metrics struct {
	registry         *prometheus.Registry
	httpRequests     *prometheus.CounterVec
	httpDuration     *prometheus.HistogramVec
	outboundRequests *prometheus.CounterVec
	outboundDuration *prometheus.HistogramVec
	kafkaProduced    *prometheus.CounterVec
}

func NewMetrics() *Metrics {
	m := &Metrics{registry: prometheus.NewRegistry()}
	m.httpRequests = m.counter("bnpb_http_requests_total", "HTTP requests served.", "route", "method", "code")
	m.httpDuration = m.histogram("bnpb_http_request_duration_seconds", "HTTP request duration.", "route", "method")
	m.outboundRequests = m.counter("bnpb_outbound_requests_total", "Calls to dependencies.",
		"dependency", "operation", "outcome")
	m.outboundDuration = m.histogram("bnpb_outbound_request_duration_seconds", "Dependency call duration.",
		"dependency", "operation")
	m.kafkaProduced = m.counter("bnpb_kafka_records_produced_total", "Kafka records produced.", "topic", "outcome")
	m.registry.MustRegister(prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))
	return m
}

func (m *Metrics) counter(name, help string, labels ...string) *prometheus.CounterVec {
	vec := prometheus.NewCounterVec(prometheus.CounterOpts{Name: name, Help: help, ConstLabels: serviceLabel()}, labels)
	m.registry.MustRegister(vec)
	return vec
}

func (m *Metrics) histogram(name, help string, labels ...string) *prometheus.HistogramVec {
	opts := prometheus.HistogramOpts{Name: name, Help: help, Buckets: durationBuckets, ConstLabels: serviceLabel()}
	vec := prometheus.NewHistogramVec(opts, labels)
	m.registry.MustRegister(vec)
	return vec
}

func serviceLabel() prometheus.Labels { return prometheus.Labels{"service": serviceName} }

// ObserveRequest counts one request under its route pattern, never its raw path.
func (m *Metrics) ObserveRequest(pattern string, status int, elapsed time.Duration) {
	method, route := splitPattern(pattern)
	m.httpRequests.WithLabelValues(route, method, strconv.Itoa(status)).Inc()
	m.httpDuration.WithLabelValues(route, method).Observe(elapsed.Seconds())
}

// OutboundCall is one finished call to a dependency.
type OutboundCall struct {
	Dependency, Operation string
	Elapsed               time.Duration
	Failed                bool
}

func (m *Metrics) ObserveOutbound(call OutboundCall) {
	outcome := "ok"
	if call.Failed {
		outcome = "error"
	}
	m.outboundRequests.WithLabelValues(call.Dependency, call.Operation, outcome).Inc()
	m.outboundDuration.WithLabelValues(call.Dependency, call.Operation).Observe(call.Elapsed.Seconds())
}

// ObserveProduced counts one record sent to topic; err is the broker's answer.
func (m *Metrics) ObserveProduced(topic string, err error) {
	outcome := "ok"
	if err != nil {
		outcome = "error"
	}
	m.kafkaProduced.WithLabelValues(topic, outcome).Inc()
}

// AdmissionSource reports the admission state the metrics read at scrape time.
type AdmissionSource interface {
	InFlight(class string) int
	Rejected(class, reason string) uint64
	Limit() int
}

// WatchAdmission exposes bnpb_admission_in_flight per class and
// bnpb_admission_rejected_total per class and reason. Values are read when Prometheus
// scrapes, so admitting a request costs no metric update.
func (m *Metrics) WatchAdmission(source AdmissionSource, classes, reasons []string) {
	m.registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "bnpb_admission_limit", Help: "Request slots this instance currently admits; it shrinks when the Aggregator is overloaded.",
		ConstLabels: prometheus.Labels{"service": serviceName},
	}, func() float64 { return float64(source.Limit()) }))
	for _, class := range classes {
		m.registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "bnpb_admission_in_flight", Help: "Requests being served, per priority class.",
			ConstLabels: prometheus.Labels{"service": serviceName, "class": class},
		}, func() float64 { return float64(source.InFlight(class)) }))
		for _, reason := range reasons {
			m.registry.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{
				Name: "bnpb_admission_rejected_total", Help: "Requests turned away, per priority class and reason.",
				ConstLabels: prometheus.Labels{"service": serviceName, "class": class, "reason": reason},
			}, func() float64 { return float64(source.Rejected(class, reason)) }))
		}
	}
}

// Handler serves the registry in Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// WithMetricsRoute serves GET /metrics next to app. The routes of app still set the
// request pattern, because app receives the same request.
func WithMetricsRoute(metrics *Metrics, app http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", metrics.Handler())
	mux.Handle("/", app)
	return mux
}

func splitPattern(pattern string) (method, route string) {
	method, route, found := strings.Cut(pattern, " ")
	if !found || route == "" {
		return "", unmatchedRoute
	}
	return method, route
}
