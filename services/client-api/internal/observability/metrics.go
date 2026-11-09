package observability

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const serviceName = "client-api"

// Metrics holds the Client API metrics of docs/api/metrics.md on a private registry,
// so tests can create many.
type Metrics struct {
	registry *prometheus.Registry
}

func NewMetrics() *Metrics {
	m := &Metrics{registry: prometheus.NewRegistry()}
	m.registry.MustRegister(prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))
	return m
}

// AdmissionSource reports the admission state the metrics read at scrape time.
type AdmissionSource interface {
	InFlight(class string) int
	Rejected(class, reason string) uint64
}

// WatchAdmission exposes bnpb_admission_in_flight per class and
// bnpb_admission_rejected_total per class and reason. Values are read when Prometheus
// scrapes, so admitting a request costs no metric update.
func (m *Metrics) WatchAdmission(source AdmissionSource, classes, reasons []string) {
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
