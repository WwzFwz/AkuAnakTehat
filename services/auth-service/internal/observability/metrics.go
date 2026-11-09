package observability

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const serviceName = "auth-service"

// unmatchedRoute labels requests no route accepted, so a scan of random paths
// cannot grow the number of series.
const unmatchedRoute = "unmatched"

var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

// Metrics holds the request metrics of docs/api/metrics.md. The service uses no
// broker, so it has no Kafka metrics.
type Metrics struct {
	registry         *prometheus.Registry
	httpRequests     *prometheus.CounterVec
	httpDuration     *prometheus.HistogramVec
	outboundRequests *prometheus.CounterVec
	outboundDuration *prometheus.HistogramVec
}

// NewMetrics registers the metrics on a private registry, so tests can create many.
func NewMetrics() *Metrics {
	m := &Metrics{registry: prometheus.NewRegistry()}
	m.httpRequests = m.counter("bnpb_http_requests_total", "HTTP requests served.", "route", "method", "code")
	m.httpDuration = m.histogram("bnpb_http_request_duration_seconds", "HTTP request duration.", "route", "method")
	m.outboundRequests = m.counter("bnpb_outbound_requests_total", "Calls to dependencies.",
		"dependency", "operation", "outcome")
	m.outboundDuration = m.histogram("bnpb_outbound_request_duration_seconds", "Dependency call duration.",
		"dependency", "operation")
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

// ObserveRedis counts one Redis call. operation is the command name, a small fixed set.
func (m *Metrics) ObserveRedis(operation string, elapsed time.Duration, err error) {
	outcome := "ok"
	if err != nil {
		outcome = "error"
	}
	m.outboundRequests.WithLabelValues("redis", operation, outcome).Inc()
	m.outboundDuration.WithLabelValues("redis", operation).Observe(elapsed.Seconds())
}

// ObserveRequest counts one request under its route pattern, never its raw path.
func (m *Metrics) ObserveRequest(pattern string, status int, elapsed time.Duration) {
	method, route := splitPattern(pattern)
	m.httpRequests.WithLabelValues(route, method, strconv.Itoa(status)).Inc()
	m.httpDuration.WithLabelValues(route, method).Observe(elapsed.Seconds())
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
