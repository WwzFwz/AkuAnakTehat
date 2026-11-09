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
	registry     *prometheus.Registry
	httpRequests *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec
}

// NewMetrics registers the metrics on a private registry, so tests can create many.
func NewMetrics() *Metrics {
	labels := prometheus.Labels{"service": serviceName}
	m := &Metrics{registry: prometheus.NewRegistry()}
	m.httpRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "bnpb_http_requests_total", Help: "HTTP requests served.", ConstLabels: labels,
	}, []string{"route", "method", "code"})
	m.httpDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "bnpb_http_request_duration_seconds", Help: "HTTP request duration.",
		Buckets: durationBuckets, ConstLabels: labels,
	}, []string{"route", "method"})
	m.registry.MustRegister(m.httpRequests, m.httpDuration,
		prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))
	return m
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
