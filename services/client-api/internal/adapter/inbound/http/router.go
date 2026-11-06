package httpapi

import (
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/client-api/internal/application"
	"example.com/akuanaktehat/client-api/internal/authn"
	"example.com/akuanaktehat/client-api/internal/authz"
	"example.com/akuanaktehat/client-api/internal/middleware"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// knownTypes are the hazard types of docs/api/hazard-event.md.
var knownTypes = map[string]bool{"SEISMIC": true, "VOLCANIC": true, "WILDFIRE": true, "COASTAL": true}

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
	pageDefault, pageMax := paging.Default, paging.Max
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { write(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		if app.Upstream.Ready(r.Context()) != nil {
			write(w, 503, map[string]string{"status": "unavailable"})
			return
		}
		write(w, 200, map[string]string{"status": "ready"})
	})
	access := gate{verifier: verifier, limits: limits}
	handler := func(w http.ResponseWriter, r *http.Request) {
		claims, release, ok := access.enter(w, r)
		if !ok {
			return
		}
		defer release()
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			write(w, 400, map[string]string{"error": "invalid_query"})
			return
		}
		for key, values := range q {
			if len(values) != 1 {
				write(w, 400, map[string]string{"error": "invalid_query"})
				return
			}
			switch key {
			case "fields", "include", "limit", "cursor", "type", "severity", "since":
			default:
				write(w, 400, map[string]string{"error": "invalid_query"})
				return
			}
		}
		var fields []string
		if q.Has("fields") {
			fields = strings.Split(q.Get("fields"), ",")
			for i := range fields {
				fields[i] = strings.TrimSpace(fields[i])
			}
		}
		raw := strings.HasSuffix(r.URL.Path, "/raw")
		if q.Has("include") {
			if q.Get("include") != "raw" {
				write(w, 400, map[string]string{"error": "invalid_include"})
				return
			}
			raw = true
		}
		if err = authz.Allowed(claims.Scope, fields, raw); err != nil {
			respondError(w, err)
			return
		}
		q.Del("fields")
		q.Del("include")
		path := strings.TrimPrefix(r.URL.Path, "/v1/hazards")
		var response any
		if path == "" || path == "/seismic" || path == "/volcanic" {
			routeType := ""
			if path == "/seismic" {
				routeType = "SEISMIC"
			}
			if path == "/volcanic" {
				routeType = "VOLCANIC"
			}
			if q.Has("type") && q.Get("type") == "" {
				write(w, 400, map[string]string{"error": "invalid_type"})
				return
			}
			if routeType != "" && q.Has("type") && q.Get("type") != routeType {
				write(w, 400, map[string]string{"error": "invalid_type"})
				return
			}
			if routeType != "" {
				q.Set("type", routeType)
			}
			if typ := q.Get("type"); typ != "" && !knownTypes[typ] {
				write(w, 400, map[string]string{"error": "invalid_type"})
				return
			}
			limit := pageDefault
			if severity := q.Get("severity"); severity != "" && severity != "NORMAL" && severity != "WASPADA" && severity != "SIAGA" && severity != "AWAS" {
				write(w, 400, map[string]string{"error": "invalid_severity"})
				return
			}
			if q.Has("severity") && q.Get("severity") == "" {
				write(w, 400, map[string]string{"error": "invalid_severity"})
				return
			}
			if since := q.Get("since"); since != "" {
				parsed, err := time.Parse(time.RFC3339, since)
				if err != nil {
					write(w, 400, map[string]string{"error": "invalid_since"})
					return
				}
				q.Set("since", parsed.UTC().Format(time.RFC3339Nano))
			} else if q.Has("since") {
				write(w, 400, map[string]string{"error": "invalid_since"})
				return
			}
			if q.Has("limit") {
				limit, err = strconv.Atoi(q.Get("limit"))
				if err != nil || limit < 1 || limit > pageMax {
					write(w, 400, map[string]string{"error": "invalid_limit"})
					return
				}
			}
			if len(q.Get("cursor")) > 2048 {
				write(w, 400, map[string]string{"error": "invalid_cursor"})
				return
			}
			if q.Has("cursor") && q.Get("cursor") == "" {
				write(w, 400, map[string]string{"error": "invalid_cursor"})
				return
			}
			q.Set("limit", strconv.Itoa(limit))
			response, err = app.List(r.Context(), claims.Scope, q, fields, raw)
		} else {
			for key := range q {
				if key != "fields" && key != "include" {
					write(w, 400, map[string]string{"error": "invalid_query"})
					return
				}
			}
			id := strings.TrimPrefix(strings.TrimSuffix(path, "/raw"), "/")
			if id == "" || strings.Contains(id, "/") || len(id) > 128 {
				write(w, 404, map[string]string{"error": "not_found"})
				return
			}
			response, err = app.Get(r.Context(), claims.Scope, id, fields, raw)
		}
		if err != nil {
			respondError(w, err)
			return
		}
		write(w, 200, response)
	}
	mux.HandleFunc("GET /v1/hazards", handler)
	mux.HandleFunc("GET /v1/hazards/{rest...}", handler)
	if extras.Reports != nil {
		reports := fieldReports{gate: access, publisher: extras.Reports}
		mux.HandleFunc("POST /field-reports", reports.serve)
		mux.HandleFunc("POST /v1/field-reports", reports.serve)
	}
	if extras.Ops != nil {
		ops := opsRoutes{gate: access, upstream: extras.Ops}
		mux.HandleFunc("GET /v1/ops/unprocessed", ops.list)
		mux.HandleFunc("GET /v1/ops/unprocessed/{id}/payload", ops.payload)
		mux.HandleFunc("POST /v1/ops/unprocessed/reprocess", ops.reprocess)
	}
	return mux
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
