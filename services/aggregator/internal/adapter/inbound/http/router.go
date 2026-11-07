package httpapi

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/application/analytics"
	"example.com/akuanaktehat/aggregator/internal/application/audit"
	"example.com/akuanaktehat/aggregator/internal/application/query"
	"example.com/akuanaktehat/aggregator/internal/application/unprocessed"
	"example.com/akuanaktehat/aggregator/internal/observability"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Keys are the credentials of each caller, per docs/api/aggregator-http.md.
type Keys struct {
	Internal  string
	Analytics string
	Audit     string
}

type HazardReader interface {
	List(ctx context.Context, filter query.HazardFilter) (query.HazardPage, error)
	Get(ctx context.Context, id string) (query.HazardDetail, error)
}

type AuditReader interface {
	Events(ctx context.Context, filter audit.EventFilter) (audit.EventPage, error)
	Checksum(ctx context.Context, source string) (audit.ChecksumReport, error)
	Location(ctx context.Context, hazardID string) (audit.LocationReport, error)
}

type OpsService interface {
	List(ctx context.Context, filter unprocessed.Filter) (unprocessed.Page, error)
	Payload(ctx context.Context, messageID string) (unprocessed.Row, error)
	Reprocess(ctx context.Context, source string, limit int) (unprocessed.Report, error)
}

type AnalyticsReader interface {
	Summarize(ctx context.Context, period analytics.Period) (analytics.Summary, error)
}

// Config wires the internal API. Timeout bounds each business request.
type Config struct {
	Hazards   HazardReader
	Audit     AuditReader
	Ops       OpsService
	Analytics AnalyticsReader
	Keys      Keys
	Timeout   time.Duration
	Metrics   *observability.Metrics
}

type handler struct {
	config     Config
	auditSlots chan struct{}
}

// maxAuditRequests is the per-instance limit of docs/api/audit.md.
const maxAuditRequests = 4

func New(config Config) http.Handler {
	h := &handler{config: config, auditSlots: make(chan struct{}, maxAuditRequests)}
	mux := http.NewServeMux()
	route := func(pattern string, serve http.HandlerFunc) { mux.Handle(pattern, h.instrument(pattern, serve)) }
	route("GET /internal/hazards", h.withKey(config.Keys.Internal, h.list))
	route("GET /internal/hazards/{id}", h.withKey(config.Keys.Internal, h.detail))
	route("GET /internal/unprocessed", h.withKey(config.Keys.Internal, h.listUnprocessed))
	route("GET /internal/unprocessed/{id}/payload", h.withKey(config.Keys.Internal, h.unprocessedPayload))
	route("POST /internal/unprocessed/reprocess", h.withKey(config.Keys.Internal, h.reprocess))
	route("GET /internal/analytics/summary", h.withKey(config.Keys.Analytics, h.summary))
	route("GET /internal/audit/events", h.withAuditToken(h.auditEvents))
	route("GET /internal/audit/checksum", h.withAuditToken(h.auditChecksum))
	route("GET /internal/audit/location", h.withAuditToken(h.auditLocation))
	route("GET /internal/audit/unprocessed", h.withAuditToken(h.auditUnprocessed))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r, id := withCorrelation(w, r)
		ctx := observability.ExtractHTTP(r.Context(), r.Header)
		mux.ServeHTTP(w, r.WithContext(observability.WithID(context.WithValue(ctx, correlationKey{}, id), id)))
	})
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeMappedError(w, r, query.ErrInvalidQuery)
		return
	}
	filter, err := parseFilter(values)
	if err != nil {
		writeMappedError(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.config.Timeout)
	defer cancel()
	page, err := h.config.Hazards.List(ctx, filter)
	if err != nil {
		writeMappedError(w, r, err)
		return
	}
	h.countPartial(r, page.Partial)
	writeJSON(w, http.StatusOK, page)
}

func (h *handler) detail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if r.URL.RawQuery != "" {
		writeMappedError(w, r, query.ErrInvalidQuery)
		return
	}
	if id == "" || strings.Contains(id, "/") {
		writeError(w, r, errorBody{http.StatusNotFound, "not_found", "hazard was not found"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.config.Timeout)
	defer cancel()
	event, err := h.config.Hazards.Get(ctx, id)
	if err != nil {
		writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, event)
}

func (h *handler) countPartial(r *http.Request, partial bool) {
	if partial && h.config.Metrics != nil {
		h.config.Metrics.QueryPartial.WithLabelValues(r.Pattern).Inc()
	}
}
