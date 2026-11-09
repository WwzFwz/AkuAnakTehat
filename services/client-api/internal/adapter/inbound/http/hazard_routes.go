package httpapi

import (
	"context"
	"example.com/akuanaktehat/client-api/internal/application"
	"example.com/akuanaktehat/client-api/internal/authz"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxCursorBytes = 2048
	maxHazardID    = 128
)

// knownTypes are the hazard types of docs/api/hazard-event.md.
var knownTypes = map[string]bool{"SEISMIC": true, "VOLCANIC": true, "WILDFIRE": true, "COASTAL": true}

var knownSeverities = map[string]bool{"NORMAL": true, "WASPADA": true, "SIAGA": true, "AWAS": true}

var listKeys = map[string]bool{
	"fields": true, "include": true, "limit": true, "cursor": true, "type": true, "severity": true, "since": true,
}

// routeTypes are the list paths below /v1/hazards and the hazard type each one fixes.
var routeTypes = map[string]string{"": "", "/seismic": "SEISMIC", "/volcanic": "VOLCANIC"}

type hazardRoutes struct {
	gate   gate
	app    application.Service
	paging Paging
}

// hazardRequest is a hazard request after the checks shared by list and detail.
type hazardRequest struct {
	query  url.Values
	reader application.Reader
	raw    bool
	path   string
}

func registerHazardRoutes(mux *http.ServeMux, routes hazardRoutes) {
	mux.HandleFunc("GET /v1/hazards", routes.serve)
	mux.HandleFunc("GET /v1/hazards/{rest...}", routes.serve)
}

func (h hazardRoutes) serve(w http.ResponseWriter, r *http.Request) {
	claims, release, ok := h.gate.enter(w, r)
	if !ok {
		return
	}
	defer release()
	request, code := parseHazardRequest(r)
	if code != "" {
		write(w, http.StatusBadRequest, map[string]string{"error": code})
		return
	}
	request.reader.Scope = claims.Scope
	if err := request.authorize(); err != nil {
		respondError(w, err)
		return
	}
	if _, isList := routeTypes[request.path]; isList {
		h.list(r.Context(), w, request)
		return
	}
	h.detail(r.Context(), w, request)
}

func (h hazardRoutes) list(ctx context.Context, w http.ResponseWriter, request hazardRequest) {
	if code := prepareListQuery(request.query, routeTypes[request.path], h.paging); code != "" {
		write(w, http.StatusBadRequest, map[string]string{"error": code})
		return
	}
	read := h.app.ListSummary
	if request.raw {
		read = h.app.ListRaw
	}
	page, err := read(ctx, request.reader, request.query)
	respond(w, page, err)
}

func (h hazardRoutes) detail(ctx context.Context, w http.ResponseWriter, request hazardRequest) {
	if len(request.query) != 0 {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid_query"})
		return
	}
	id, ok := hazardID(request.path)
	if !ok {
		write(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	read := h.app.GetSummary
	if request.raw {
		read = h.app.GetRaw
	}
	hazard, err := read(ctx, request.reader, id)
	respond(w, hazard, err)
}

// authorize applies the summary or the raw policy, as the path or include asked.
func (r hazardRequest) authorize() error {
	if r.raw {
		return authz.AllowedRaw(r.reader.Scope, r.reader.Fields)
	}
	return authz.Allowed(r.reader.Scope, r.reader.Fields)
}

func respond(w http.ResponseWriter, body any, err error) {
	if err != nil {
		respondError(w, err)
		return
	}
	write(w, http.StatusOK, body)
}

// parseHazardRequest applies the checks shared by list and detail and returns an
// error code when the request is invalid.
func parseHazardRequest(r *http.Request) (hazardRequest, string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || !hasOnlyListKeys(query) {
		return hazardRequest{}, "invalid_query"
	}
	raw := strings.HasSuffix(r.URL.Path, "/raw")
	if query.Has("include") {
		if query.Get("include") != "raw" {
			return hazardRequest{}, "invalid_include"
		}
		raw = true
	}
	request := hazardRequest{query: query, reader: application.Reader{Fields: requestedFields(query)}, raw: raw,
		path: strings.TrimPrefix(r.URL.Path, "/v1/hazards")}
	query.Del("fields")
	query.Del("include")
	return request, ""
}

func hasOnlyListKeys(query url.Values) bool {
	for key, values := range query {
		if len(values) != 1 || !listKeys[key] {
			return false
		}
	}
	return true
}

func requestedFields(query url.Values) []string {
	if !query.Has("fields") {
		return nil
	}
	fields := strings.Split(query.Get("fields"), ",")
	for i := range fields {
		fields[i] = strings.TrimSpace(fields[i])
	}
	return fields
}

// prepareListQuery validates the list filters in place and fills in the route type
// and the page size the Aggregator expects.
func prepareListQuery(query url.Values, routeType string, paging Paging) string {
	for _, check := range []func(url.Values) string{
		func(q url.Values) string { return applyRouteType(q, routeType) },
		checkSeverity,
		normaliseSince,
		func(q url.Values) string { return applyLimit(q, paging) },
		checkCursor,
	} {
		if code := check(query); code != "" {
			return code
		}
	}
	return ""
}

func applyRouteType(query url.Values, routeType string) string {
	if query.Has("type") && query.Get("type") == "" {
		return "invalid_type"
	}
	if routeType != "" && query.Has("type") && query.Get("type") != routeType {
		return "invalid_type"
	}
	if routeType != "" {
		query.Set("type", routeType)
	}
	if typ := query.Get("type"); typ != "" && !knownTypes[typ] {
		return "invalid_type"
	}
	return ""
}

func checkSeverity(query url.Values) string {
	if query.Has("severity") && !knownSeverities[query.Get("severity")] {
		return "invalid_severity"
	}
	return ""
}

func normaliseSince(query url.Values) string {
	if !query.Has("since") {
		return ""
	}
	parsed, err := time.Parse(time.RFC3339, query.Get("since"))
	if err != nil {
		return "invalid_since"
	}
	query.Set("since", parsed.UTC().Format(time.RFC3339Nano))
	return ""
}

func applyLimit(query url.Values, paging Paging) string {
	limit := paging.Default
	if query.Has("limit") {
		parsed, err := strconv.Atoi(query.Get("limit"))
		if err != nil || parsed < 1 || parsed > paging.Max {
			return "invalid_limit"
		}
		limit = parsed
	}
	query.Set("limit", strconv.Itoa(limit))
	return ""
}

func checkCursor(query url.Values) string {
	if query.Has("cursor") && (query.Get("cursor") == "" || len(query.Get("cursor")) > maxCursorBytes) {
		return "invalid_cursor"
	}
	return ""
}

func hazardID(path string) (string, bool) {
	id := strings.TrimPrefix(strings.TrimSuffix(path, "/raw"), "/")
	return id, id != "" && !strings.Contains(id, "/") && len(id) <= maxHazardID
}
