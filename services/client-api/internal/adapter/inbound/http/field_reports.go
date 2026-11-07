package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/client-api/internal/application"
	"example.com/akuanaktehat/client-api/internal/authz"
	"example.com/akuanaktehat/client-api/internal/observability"
	"io"
	"mime"
	"net/http"
	"time"
)

const (
	maxReportBytes = 16 << 10
	publishTimeout = 2 * time.Second
)

type fieldReports struct {
	gate      gate
	publisher application.ReportPublisher
}

// serve answers 202 only after Kafka acknowledged the report, never before.
func (f fieldReports) serve(w http.ResponseWriter, r *http.Request) {
	claims, release, ok := f.gate.enter(w, r)
	if !ok {
		return
	}
	defer release()
	if !authz.Has(claims.Scope, "field-report:write") {
		write(w, http.StatusForbidden, map[string]string{"error": "insufficient_scope"})
		return
	}
	report, status, code := readReport(r)
	if status != 0 {
		write(w, status, map[string]string{"error": code})
		return
	}
	report.ClientID, report.ReceivedAt = claims.Subject, time.Now().UTC()
	ctx, cancel := context.WithTimeout(r.Context(), publishTimeout)
	defer cancel()
	if err := f.publisher.Publish(ctx, report, observability.ID(r.Context())); err != nil {
		w.Header().Set("Retry-After", "1")
		write(w, http.StatusServiceUnavailable, map[string]string{"error": "dependency_unavailable"})
		return
	}
	write(w, http.StatusAccepted, map[string]string{"report_id": report.ReportID, "status": "accepted",
		"received_at": report.ReceivedAt.Format(time.RFC3339Nano)})
}

// readReport decodes the body strictly: an unknown field is rejected so the client
// knows it was not stored.
func readReport(r *http.Request) (application.FieldReport, int, string) {
	var report application.FieldReport
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return report, http.StatusUnsupportedMediaType, "unsupported_media_type"
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxReportBytes+1))
	if err != nil {
		return report, http.StatusBadRequest, "invalid_report"
	}
	if len(body) > maxReportBytes {
		return report, http.StatusRequestEntityTooLarge, "body_too_large"
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&report); err != nil || decoder.More() {
		return report, http.StatusBadRequest, "invalid_report"
	}
	if err = report.Validate(time.Now()); errors.Is(err, application.ErrInvalidReport) {
		return report, http.StatusBadRequest, "invalid_report"
	}
	return report, 0, ""
}
