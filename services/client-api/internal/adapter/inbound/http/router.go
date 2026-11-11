package httpapi

import (
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/client-api/internal/application"
	"example.com/akuanaktehat/client-api/internal/authn"
	"example.com/akuanaktehat/client-api/internal/authz"
	"example.com/akuanaktehat/client-api/internal/middleware"
	"net/http"
)

func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Extras are the M2 routes; each is optional so M1 tests keep building the router alone.
type Extras struct {
	Reports application.ReportPublisher
	Ops     OpsForwarder
}

func New(app application.Service, verifier authn.Verifier, limits *middleware.Limits, pageDefault, pageMax int) http.Handler {
	return NewWithExtras(app, verifier, limits, Paging{Default: pageDefault, Max: pageMax}, Extras{})
}

// Paging bounds list requests.
type Paging struct{ Default, Max int }

func NewWithExtras(app application.Service, verifier authn.Verifier, limits *middleware.Limits, paging Paging, extras Extras) http.Handler {
	mux := http.NewServeMux()
	access := gate{verifier: verifier, limits: limits}
	registerHealthRoutes(mux)
	registerHazardRoutes(mux, hazardRoutes{gate: access, app: app, paging: paging})
	if extras.Reports != nil {
		registerFieldReportRoutes(mux, fieldReports{gate: access, publisher: extras.Reports})
	}
	if extras.Ops != nil {
		registerOpsRoutes(mux, opsRoutes{gate: access, upstream: extras.Ops})
	}
	return mux
}

// registerHealthRoutes answers readiness without calling the Aggregator: one Aggregator
// changing version must not take every Client API instance out of the load balancer,
// and a request that finds the Aggregator down already gets 503 with partial data.
func registerHealthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		write(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		write(w, 200, map[string]string{"status": "ready"})
	})
}

func registerFieldReportRoutes(mux *http.ServeMux, reports fieldReports) {
	mux.HandleFunc("POST /field-reports", reports.serve)
	mux.HandleFunc("POST /v1/field-reports", reports.serve)
}

func registerOpsRoutes(mux *http.ServeMux, ops opsRoutes) {
	mux.HandleFunc("GET /v1/ops/unprocessed", ops.list)
	mux.HandleFunc("GET /v1/ops/unprocessed/{id}/payload", ops.payload)
	mux.HandleFunc("POST /v1/ops/unprocessed/reprocess", ops.reprocess)
}

func respondError(w http.ResponseWriter, err error) {
	status, code := 503, "dependency_unavailable"
	switch {
	case errors.Is(err, authz.ErrForbidden):
		status, code = 403, "insufficient_scope"
	case errors.Is(err, authz.ErrFields):
		status, code = 400, "invalid_fields"
	case errors.Is(err, application.ErrNotFound):
		status, code = 404, "not_found"
	case errors.Is(err, application.ErrInvalidType):
		status, code = 400, "invalid_type"
	case errors.Is(err, application.ErrInvalidSeverity):
		status, code = 400, "invalid_severity"
	case errors.Is(err, application.ErrInvalidSince):
		status, code = 400, "invalid_since"
	case errors.Is(err, application.ErrInvalidLimit):
		status, code = 400, "invalid_limit"
	case errors.Is(err, application.ErrInvalidCursor):
		status, code = 400, "invalid_cursor"
	case errors.Is(err, application.ErrQuery):
		status, code = 400, "invalid_query"
	case errors.Is(err, application.ErrOverloaded):
		status, code = 429, "upstream_overloaded"
		w.Header().Set("Retry-After", "1")
	}
	write(w, status, map[string]string{"error": code})
}
