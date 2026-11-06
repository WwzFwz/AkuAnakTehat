package httpapi

import (
	"context"
	"encoding/json"
	"example.com/akuanaktehat/aggregator/internal/application/analytics"
	"example.com/akuanaktehat/aggregator/internal/application/unprocessed"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// opsItem is one row of /internal/unprocessed, per docs/api/ops.md.
type opsItem struct {
	auditUnprocessedItem
	Kind             string    `json:"kind"`
	Endpoint         string    `json:"endpoint"`
	CorrelationID    string    `json:"correlation_id"`
	SourceRefID      *string   `json:"source_ref_id"`
	LastAttemptAt    time.Time `json:"last_attempt_at"`
	PayloadSize      int64     `json:"payload_size"`
	PayloadSHA256    string    `json:"payload_sha256"`
	PayloadTruncated bool      `json:"payload_truncated"`
}

type opsPage struct {
	Items            []opsItem `json:"items"`
	NextCursor       *string   `json:"next_cursor"`
	Partial          bool      `json:"partial"`
	UnavailableUnits []string  `json:"unavailable_units"`
}

func (h *handler) listUnprocessed(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeMappedError(w, r, unprocessed.ErrBadRequest)
		return
	}
	filter, err := unprocessedFilter(values)
	if err != nil {
		writeMappedError(w, r, err)
		return
	}
	filter.Status = values.Get("status")
	ctx, cancel := context.WithTimeout(r.Context(), h.config.Timeout)
	defer cancel()
	page, err := h.config.Ops.List(ctx, filter)
	if err != nil {
		writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toOpsPage(page))
}

func unprocessedFilter(values url.Values) (unprocessed.Filter, error) {
	filter := unprocessed.Filter{Source: values.Get("source")}
	var err error
	if filter.Limit, err = optionalLimit(values); err != nil {
		return filter, unprocessed.ErrBadRequest
	}
	if values.Has("cursor") {
		cursor, decodeErr := unprocessed.DecodeCursor(values.Get("cursor"))
		if decodeErr != nil {
			return filter, unprocessed.ErrBadRequest
		}
		filter.After = &cursor
	}
	return filter, nil
}

func toOpsPage(page unprocessed.Page) opsPage {
	body := opsPage{Items: make([]opsItem, len(page.Rows)), NextCursor: page.NextCursor, Partial: page.Partial, UnavailableUnits: page.UnavailableUnits}
	for i, row := range page.Rows {
		item := opsItem{Kind: row.Kind, Endpoint: row.Endpoint, CorrelationID: row.CorrelationID, LastAttemptAt: row.LastAttemptAt,
			PayloadSize: row.Truncation.Size, PayloadSHA256: row.Truncation.SHA256, PayloadTruncated: row.Truncation.Truncated}
		item.auditUnprocessedItem = auditUnprocessedItem{MessageID: row.MessageID, Source: row.Source, ReceivedAt: row.ReceivedAt,
			Reason: row.Reason, Retryable: row.Retryable, Attempts: row.Attempts, Status: row.Status}
		if row.RefID != "" {
			ref := row.RefID
			item.SourceRefID = &ref
		}
		body.Items[i] = item
	}
	return body
}

func (h *handler) unprocessedPayload(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), h.config.Timeout)
	defer cancel()
	row, err := h.config.Ops.Payload(ctx, r.PathValue("id"))
	if err != nil {
		writeMappedError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Payload-Sha256", row.Truncation.SHA256)
	w.Header().Set("X-Payload-Truncated", strconv.FormatBool(row.Truncation.Truncated))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(row.Payload)
}

type reprocessRequest struct {
	Source string `json:"source"`
	Limit  int    `json:"limit"`
}

const maxReprocessBody = 4 << 10

func (h *handler) reprocess(w http.ResponseWriter, r *http.Request) {
	var request reprocessRequest
	body, err := io.ReadAll(io.LimitReader(r.Body, maxReprocessBody+1))
	if err != nil || len(body) > maxReprocessBody || (len(body) > 0 && json.Unmarshal(body, &request) != nil) {
		writeMappedError(w, r, errInvalidBody)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	report, err := h.config.Ops.Reprocess(ctx, request.Source, request.Limit)
	if err != nil {
		writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (h *handler) summary(w http.ResponseWriter, r *http.Request) {
	period, err := periodOf(r.URL.Query())
	if err != nil {
		writeMappedError(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*h.config.Timeout)
	defer cancel()
	summary, err := h.config.Analytics.Summarize(ctx, period)
	if err != nil {
		writeMappedError(w, r, err)
		return
	}
	h.countPartial(r, summary.Partial)
	writeJSON(w, http.StatusOK, summary)
}

func periodOf(values url.Values) (analytics.Period, error) {
	period := analytics.Period{Bucket: values.Get("bucket")}
	for key, target := range map[string]**time.Time{"from": &period.From, "to": &period.To} {
		if !values.Has(key) {
			continue
		}
		stamp, err := time.Parse(time.RFC3339Nano, values.Get(key))
		if err != nil {
			return period, analytics.ErrInvalidRange
		}
		stamp = stamp.UTC()
		*target = &stamp
	}
	return period, nil
}
