package observability

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const serviceName = "aggregator"

var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

// Metrics holds every Aggregator metric from docs/api/metrics.md.
type Metrics struct {
	registry         *prometheus.Registry
	HTTPRequests     *prometheus.CounterVec
	HTTPDuration     *prometheus.HistogramVec
	OutboundRequests *prometheus.CounterVec
	OutboundDuration *prometheus.HistogramVec
	KafkaProduced    *prometheus.CounterVec
	KafkaConsumed    *prometheus.CounterVec
	PollLeader       *prometheus.GaugeVec
	PollCycles       *prometheus.CounterVec
	PollFenced       *prometheus.CounterVec
	IngestRecords    *prometheus.CounterVec
	IngestLag        *prometheus.HistogramVec
	ShardUp          *prometheus.GaugeVec
	ShardCopies      *prometheus.GaugeVec
	ShardRows        *prometheus.GaugeVec
	ShardWrites      *prometheus.CounterVec
	QueryPartial     *prometheus.CounterVec
	OutboxPending    *prometheus.GaugeVec
	OutboxOwner      *prometheus.GaugeVec
	UnprocessedOpen  *prometheus.GaugeVec
	FieldReports     *prometheus.CounterVec
}

// NewMetrics registers the metrics on a private registry, so tests can create many.
func NewMetrics() *Metrics {
	m := &Metrics{registry: prometheus.NewRegistry()}
	m.registerTraffic()
	m.registerIngest()
	m.registerStorage()
	m.registry.MustRegister(prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))
	return m
}

func (m *Metrics) registerTraffic() {
	m.HTTPRequests = m.counter("bnpb_http_requests_total", "HTTP requests served.", "route", "method", "code")
	m.HTTPDuration = m.histogram("bnpb_http_request_duration_seconds", "HTTP request duration.", "route", "method")
	m.OutboundRequests = m.counter("bnpb_outbound_requests_total", "Calls to dependencies.", "dependency", "operation", "outcome")
	m.OutboundDuration = m.histogram("bnpb_outbound_request_duration_seconds", "Dependency call duration.", "dependency", "operation")
	m.KafkaProduced = m.counter("bnpb_kafka_records_produced_total", "Kafka records produced.", "topic", "outcome")
	m.KafkaConsumed = m.counter("bnpb_kafka_records_consumed_total", "Kafka records consumed.", "topic", "outcome")
}

func (m *Metrics) registerIngest() {
	m.PollLeader = m.gauge("bnpb_poll_leader", "1 when this instance leads the source.", "source")
	m.PollCycles = m.counter("bnpb_poll_cycles_total", "Poll cycles by outcome.", "source", "outcome")
	m.PollFenced = m.counter("bnpb_poll_fenced_total", "Cycles rejected because a newer leader exists.", "source")
	m.IngestRecords = m.counter("bnpb_ingest_records_total", "Ingested records by outcome.", "kind", "source", "outcome")
	m.IngestLag = m.histogram("bnpb_ingest_lag_seconds", "From received_at to stored.", "kind", "source")
	m.FieldReports = m.counter("bnpb_field_reports_total", "Field reports by outcome.", "outcome")
}

func (m *Metrics) registerStorage() {
	m.ShardUp = m.gauge("bnpb_shard_up", "1 when the storage copy answered its last check.", "unit", "role")
	m.ShardCopies = m.gauge("bnpb_shard_healthy_copies", "Healthy copies per shard.", "shard")
	m.ShardRows = m.gauge("bnpb_shard_hazard_rows", "HazardEvents per shard and source.", "shard", "source")
	m.ShardWrites = m.counter("bnpb_shard_writes_total", "HazardEvent rows written per shard.", "shard")
	m.QueryPartial = m.counter("bnpb_query_partial_total", "Answers marked partial.", "route")
	m.OutboxPending = m.gauge("bnpb_outbox_pending", "Unpublished outbox rows.", "shard")
	m.OutboxOwner = m.gauge("bnpb_outbox_relay_owner", "1 when this instance relays the shard outbox.", "shard")
	m.UnprocessedOpen = m.gauge("bnpb_unprocessed_messages", "Retrying and parked messages.", "source", "status")
}

func (m *Metrics) counter(name, help string, labels ...string) *prometheus.CounterVec {
	vec := prometheus.NewCounterVec(prometheus.CounterOpts{Name: name, Help: help, ConstLabels: serviceLabel()}, labels)
	m.registry.MustRegister(vec)
	return vec
}

func (m *Metrics) gauge(name, help string, labels ...string) *prometheus.GaugeVec {
	vec := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: name, Help: help, ConstLabels: serviceLabel()}, labels)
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

// Handler serves the registry in Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// Bool turns a state into a gauge value.
func Bool(value bool) float64 {
	if value {
		return 1
	}
	return 0
}
