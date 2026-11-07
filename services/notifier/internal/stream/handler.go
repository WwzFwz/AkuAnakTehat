// Package stream serves the alert SSE stream for Tim Lapangan and takes receipts.
// The contract is docs/api/alerts.md.
package stream

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"example.com/akuanaktehat/notifier/internal/alerts"
	"example.com/akuanaktehat/notifier/internal/authn"
)

// ScopeAlertRead is the scope a token needs, from docs/api/token-http.md.
const ScopeAlertRead = "alert:read"

// Verifier checks an access token.
type Verifier interface {
	Verify(raw string) (authn.Claims, error)
}

// Recorder receives delivery numbers.
type Recorder interface {
	RecordDelivery(path string, latency time.Duration)
}

// Deps configure the endpoints.
type Deps struct {
	Verifier  Verifier
	Store     *alerts.Store
	Hub       *alerts.Hub
	Window    time.Duration
	Resend    time.Duration
	Heartbeat time.Duration
	// RegularBatch caps the regular alerts written per resend pass.
	RegularBatch int
	Recorder     Recorder
	Logger       *slog.Logger
	Now          func() time.Time
}

var deviceID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// Register adds the routes. Without a verifier the routes answer 503, so a Notifier
// started without the JWT key never serves alerts unauthenticated.
func Register(mux *http.ServeMux, deps Deps) {
	mux.HandleFunc("GET /v1/alerts/stream", deps.authorized(deps.serveStream))
	mux.HandleFunc("POST /v1/alerts/{id}/receipt", deps.authorized(deps.receipt))
	mux.HandleFunc("GET /alerts", deps.list)
}

type caller struct {
	client string
	device string
}

func (d Deps) authorized(next func(http.ResponseWriter, *http.Request, caller)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if d.Verifier == nil {
			fail(w, problem{http.StatusServiceUnavailable, "alerts_disabled", "Notifier berjalan tanpa kunci JWT"})
			return
		}
		raw, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		claims, err := d.Verifier.Verify(raw)
		if !found || err != nil {
			fail(w, problem{http.StatusUnauthorized, "unauthorized", "token tidak valid"})
			return
		}
		if !hasScope(claims.Scope, ScopeAlertRead) {
			fail(w, problem{http.StatusForbidden, "forbidden", "token tidak memiliki scope alert:read"})
			return
		}
		device := firstNonEmpty(r.Header.Get("X-Device-ID"), r.URL.Query().Get("device_id"))
		if !deviceID.MatchString(device) {
			fail(w, problem{http.StatusBadRequest, "bad_request", "device_id wajib, 1..64 karakter [A-Za-z0-9._-]"})
			return
		}
		next(w, r, caller{client: claims.Subject, device: device})
	}
}

func (d Deps) receipt(w http.ResponseWriter, r *http.Request, who caller) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		fail(w, problem{http.StatusBadRequest, "bad_request", "alert_id tidak valid"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	alert, first, err := d.Store.Receipt(ctx, id, who.device, who.client)
	switch {
	case errors.Is(err, alerts.ErrNotFound):
		fail(w, problem{http.StatusNotFound, "not_found", "alert tidak ditemukan"})
		return
	case err != nil:
		fail(w, problem{http.StatusServiceUnavailable, "unavailable", "penyimpanan tanda terima gagal"})
		return
	}
	latency := d.Now().Sub(alert.ReceivedAt)
	if first {
		d.Recorder.RecordDelivery(alert.Path, latency)
	}
	d.Logger.Info("alert_receipt", "alert_id", id, "hazard_id", alert.HazardID, "path", alert.Path, "device_id", who.device,
		"first_receipt", first, "latency_ms", latency.Milliseconds(), "correlation_id", "alert-"+strconv.FormatInt(id, 10))
	write(w, http.StatusOK, map[string]any{"alert_id": id, "device_id": who.device, "first_receipt": first})
}

func (d Deps) list(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	limit, err := strconv.Atoi(firstNonEmpty(r.URL.Query().Get("limit"), "100"))
	if err != nil || limit < 1 || limit > 1000 {
		fail(w, problem{http.StatusBadRequest, "bad_request", "limit harus 1..1000"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	items, err := d.Store.List(ctx, after, limit)
	if err != nil {
		fail(w, problem{http.StatusServiceUnavailable, "unavailable", "penyimpanan tidak dapat dibaca"})
		return
	}
	var next *int64
	if len(items) == limit {
		next = &items[len(items)-1].ID
	}
	write(w, http.StatusOK, map[string]any{"items": items, "next_after": next})
}

func hasScope(scopes, wanted string) bool {
	for _, scope := range strings.Fields(scopes) {
		if scope == wanted {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// problem is an error answer in the format of docs/api/alerts.md.
type problem struct {
	status        int
	code, message string
}

func fail(w http.ResponseWriter, p problem) {
	write(w, p.status, map[string]any{"error": map[string]string{"code": p.code, "message": p.message}})
}

func write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
