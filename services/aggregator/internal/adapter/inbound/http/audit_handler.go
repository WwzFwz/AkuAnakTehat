package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/audit"
	"example.com/akuanaktehat/aggregator/internal/application/unprocessed"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// auditError is the error shape of Appendix A.
type auditError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeAuditError(w http.ResponseWriter, status int, code, message string) {
	var body auditError
	body.Error.Code, body.Error.Message = code, message
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "1")
	}
	writeJSON(w, status, body)
}

func writeAuditFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, audit.ErrBadRequest), errors.Is(err, unprocessed.ErrBadRequest):
		writeAuditError(w, http.StatusBadRequest, "bad_request", "parameter tidak valid")
	case errors.Is(err, audit.ErrNotFound):
		writeAuditError(w, http.StatusNotFound, "not_found", "hazard_id tidak ditemukan")
	default:
		writeAuditError(w, http.StatusServiceUnavailable, "unavailable", "tidak ada unit penyimpanan yang terjangkau")
	}
}

// withAuditToken checks the Bearer audit token and the concurrency limit.
func (h *handler) withAuditToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		expected := h.config.Keys.Audit
		if !found || expected == "" || subtle.ConstantTimeCompare([]byte(token), []byte(expected)) != 1 {
			writeAuditError(w, http.StatusUnauthorized, "unauthorized", "token tidak valid")
			return
		}
		select {
		case h.auditSlots <- struct{}{}:
			defer func() { <-h.auditSlots }()
			next(w, r)
		default:
			writeAuditError(w, http.StatusTooManyRequests, "too_many_requests", "terlalu banyak permintaan audit bersamaan")
		}
	}
}

func (h *handler) auditEvents(w http.ResponseWriter, r *http.Request) {
	values, err := auditParams(r, "source", "since", "limit", "cursor")
	if err != nil {
		writeAuditFailure(w, err)
		return
	}
	filter, err := eventFilter(values)
	if err != nil {
		writeAuditFailure(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.config.Timeout)
	defer cancel()
	page, err := h.config.Audit.Events(ctx, filter)
	if err != nil {
		writeAuditFailure(w, err)
		return
	}
	h.countPartial(r, page.Partial)
	writeJSON(w, http.StatusOK, page)
}

func eventFilter(values url.Values) (audit.EventFilter, error) {
	filter := audit.EventFilter{Source: values.Get("source")}
	var err error
	if filter.Limit, err = optionalLimit(values); err != nil {
		return filter, audit.ErrBadRequest
	}
	if values.Has("since") {
		since, parseErr := time.Parse(time.RFC3339Nano, values.Get("since"))
		if parseErr != nil {
			return filter, audit.ErrBadRequest
		}
		since = since.UTC()
		filter.Since = &since
	}
	if values.Has("cursor") {
		cursor, decodeErr := audit.DecodeCursor(values.Get("cursor"))
		if decodeErr != nil {
			return filter, audit.ErrBadRequest
		}
		filter.After = &cursor
	}
	return filter, nil
}

func (h *handler) auditChecksum(w http.ResponseWriter, r *http.Request) {
	values, err := auditParams(r, "source")
	if err != nil {
		writeAuditFailure(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*h.config.Timeout)
	defer cancel()
	report, err := h.config.Audit.Checksum(ctx, values.Get("source"))
	if err != nil {
		writeAuditFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (h *handler) auditLocation(w http.ResponseWriter, r *http.Request) {
	values, err := auditParams(r, "hazard_id")
	if err != nil {
		writeAuditFailure(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.config.Timeout)
	defer cancel()
	report, err := h.config.Audit.Location(ctx, values.Get("hazard_id"))
	if err != nil {
		writeAuditFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// auditUnprocessedPage follows Appendix A: partial fields appear only when a unit is missing.
type auditUnprocessedPage struct {
	Items            []auditUnprocessedItem `json:"items"`
	NextCursor       *string                `json:"next_cursor"`
	Partial          *bool                  `json:"partial,omitempty"`
	UnavailableUnits []string               `json:"unavailable_units,omitempty"`
}

type auditUnprocessedItem struct {
	MessageID  string    `json:"message_id"`
	Source     string    `json:"source"`
	ReceivedAt time.Time `json:"received_at"`
	Reason     string    `json:"reason"`
	Retryable  bool      `json:"retryable"`
	Attempts   int       `json:"attempts"`
	Status     string    `json:"status"`
}

func (h *handler) auditUnprocessed(w http.ResponseWriter, r *http.Request) {
	values, err := auditParams(r, "source", "limit", "cursor")
	if err != nil {
		writeAuditFailure(w, err)
		return
	}
	filter, err := unprocessedFilter(values)
	if err != nil {
		writeAuditFailure(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.config.Timeout)
	defer cancel()
	page, err := h.config.Ops.List(ctx, filter)
	if err != nil {
		writeAuditFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toAuditUnprocessed(page))
}

func toAuditUnprocessed(page unprocessed.Page) auditUnprocessedPage {
	body := auditUnprocessedPage{Items: make([]auditUnprocessedItem, len(page.Rows)), NextCursor: page.NextCursor}
	for i, row := range page.Rows {
		body.Items[i] = auditUnprocessedItem{MessageID: row.MessageID, Source: row.Source, ReceivedAt: row.ReceivedAt,
			Reason: row.Reason, Retryable: row.Retryable, Attempts: row.Attempts, Status: row.Status}
	}
	if page.Partial {
		partial := true
		body.Partial, body.UnavailableUnits = &partial, page.UnavailableUnits
	}
	return body
}

// auditParams rejects unknown or repeated parameters, so typos never widen a query.
func auditParams(r *http.Request, allowed ...string) (url.Values, error) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, audit.ErrBadRequest
	}
	for key, entries := range values {
		if len(entries) != 1 || !contains(allowed, key) {
			return nil, audit.ErrBadRequest
		}
	}
	return values, nil
}

func optionalLimit(values url.Values) (int, error) {
	if !values.Has("limit") {
		return 0, nil
	}
	limit, err := strconv.Atoi(values.Get("limit"))
	if err != nil || limit < 1 {
		return 0, audit.ErrBadRequest
	}
	return limit, nil
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
