package httpapi

import (
	"encoding/json"
	"example.com/akuanaktehat/pvmbg-mock/internal/auth"
	"example.com/akuanaktehat/pvmbg-mock/internal/breaking"
	"example.com/akuanaktehat/pvmbg-mock/internal/simulation"
	"io"
	"net/http"
)

const maxAdminBody = 4096

type adminDeps struct {
	adminHash   string
	keyRequired bool
	state       *simulation.State
}

type outageBody struct {
	Enabled *bool  `json:"enabled"`
	Mode    string `json:"mode"`
}

type schemaBody struct {
	Version *int    `json:"version"`
	Enabled *bool   `json:"enabled"`
	Mode    *string `json:"mode"`
}

func registerAdminRoutes(mux *http.ServeMux, deps adminDeps) {
	mux.HandleFunc("POST /admin/outage", deps.requireKey(deps.outage))
	mux.HandleFunc("POST /admin/schema-version", deps.requireKey(deps.schemaVersion))
}

func (a adminDeps) requireKey(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.keyRequired && !auth.Matches(r.Header.Get("X-Admin-Key"), a.adminHash) {
			failure(w, 401, "invalid admin credentials")
			return
		}
		next(w, r)
	}
}

func (a adminDeps) outage(w http.ResponseWriter, r *http.Request) {
	var body outageBody
	if !decode(w, r, &body) {
		return
	}
	if body.Mode != "" && body.Mode != "hang" && body.Mode != "error" {
		failure(w, 400, "mode must be hang or error")
		return
	}
	writeJSON(w, 200, a.state.Outage(body.Enabled, body.Mode))
}

func (a adminDeps) schemaVersion(w http.ResponseWriter, r *http.Request) {
	var body schemaBody
	if !decode(w, r, &body) {
		return
	}
	if selectors(body.Version != nil, body.Enabled != nil, body.Mode != nil) > 1 {
		failure(w, 400, "use only one of version, enabled, or mode")
		return
	}
	if body.Mode != nil {
		a.setBreakingMode(w, *body.Mode)
		return
	}
	version, ok := body.version()
	if !ok {
		failure(w, 400, "version must be 1 or 2")
		return
	}
	writeJSON(w, 200, a.state.Schema(version))
}

func (a adminDeps) setBreakingMode(w http.ResponseWriter, mode string) {
	if !breaking.Valid(mode) {
		failure(w, 400, "mode must be none, rename, type_change, missing_field, truncated, deep, invalid_utf8, or oversized")
		return
	}
	writeJSON(w, 200, a.state.Breaking(mode))
}

// version returns the schema version the body asks for, where 0 toggles the current one.
func (b schemaBody) version() (int, bool) {
	switch {
	case b.Version != nil:
		return *b.Version, *b.Version == 1 || *b.Version == 2
	case b.Enabled == nil:
		return 0, true
	case *b.Enabled:
		return 2, true
	}
	return 1, true
}

func selectors(present ...bool) int {
	count := 0
	for _, isSet := range present {
		if isSet {
			count++
		}
	}
	return count
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBody)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		if err == io.EOF {
			return true
		}
		failure(w, 400, "invalid JSON body")
		return false
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		failure(w, 400, "body must contain one JSON object")
		return false
	}
	return true
}
