package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/canonicalize"
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"
)

// FieldReport is a Tim Lapangan report as stored by the Aggregator.
type FieldReport struct {
	ReportID      string
	ClientID      string
	ReceivedAt    time.Time
	CorrelationID string
	Payload       json.RawMessage
	ContentSHA256 string
}

type FieldReportOutcome string

const (
	ReportStored    FieldReportOutcome = "stored"
	ReportDuplicate FieldReportOutcome = "duplicate"
	ReportConflict  FieldReportOutcome = "conflict"
)

type fieldReportBody struct {
	ReportID    string    `json:"report_id"`
	ObservedAt  time.Time `json:"observed_at"`
	Category    string    `json:"category"`
	AreaName    string    `json:"area_name"`
	Latitude    *float64  `json:"latitude"`
	Longitude   *float64  `json:"longitude"`
	Description string    `json:"description"`
	HazardID    string    `json:"hazard_id"`
	ClientID    string    `json:"client_id"`
	ReceivedAt  time.Time `json:"received_at"`
}

var (
	uuidPattern    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	reportCategory = map[string]bool{"damage": true, "casualty": true, "evacuation": true, "logistics": true, "other": true}
)

// ErrInvalidReport is the parked reason for reports that break docs/api/field-reports.md.
var ErrInvalidReport = errors.New("invalid_report")

func (s *Service) handleFieldReport(ctx context.Context, message Message) (Result, error) {
	report, err := parseFieldReport(message)
	if err != nil {
		return s.park(ctx, message, err, recordRef{})
	}
	outcome, err := s.Store.SaveFieldReport(ctx, report)
	if err != nil {
		return Result{}, err
	}
	if outcome == ReportStored {
		return Result{Stored: 1}, nil
	}
	return Result{Unchanged: 1}, nil
}

func parseFieldReport(message Message) (FieldReport, error) {
	if err := canonicalize.CheckReadable(message.Payload); err != nil {
		return FieldReport{}, err
	}
	var body fieldReportBody
	if err := json.Unmarshal(message.Payload, &body); err != nil {
		return FieldReport{}, fmt.Errorf("%w: body tidak sesuai kontrak", ErrInvalidReport)
	}
	if problem := body.problem(); problem != "" {
		return FieldReport{}, fmt.Errorf("%w: %s", ErrInvalidReport, problem)
	}
	if body.ReportID != message.ID {
		return FieldReport{}, fmt.Errorf("%w: report_id berbeda dengan message_id", ErrInvalidReport)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, message.Payload); err != nil {
		return FieldReport{}, fmt.Errorf("%w: body tidak sesuai kontrak", ErrInvalidReport)
	}
	content, err := reportContent(message.Payload)
	if err != nil {
		return FieldReport{}, fmt.Errorf("%w: body tidak sesuai kontrak", ErrInvalidReport)
	}
	return FieldReport{ReportID: body.ReportID, ClientID: body.ClientID, ReceivedAt: body.ReceivedAt.UTC(),
		CorrelationID: message.CorrelationID, Payload: compact.Bytes(), ContentSHA256: digest(content)}, nil
}

// reportContent is what the client sent, without received_at: a resend of the same
// report arrives later but is still the same report, not a conflict.
func reportContent(payload []byte) ([]byte, error) {
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(payload, &fields); err != nil {
		return nil, err
	}
	delete(fields, "received_at")
	return json.Marshal(fields)
}

func (b fieldReportBody) problem() string {
	switch {
	case !uuidPattern.MatchString(b.ReportID):
		return "report_id harus UUID huruf kecil"
	case b.ObservedAt.IsZero() || b.ReceivedAt.IsZero():
		return "observed_at dan received_at wajib diisi"
	case !reportCategory[b.Category]:
		return "category tidak dikenal"
	case !textWithin(b.AreaName, 200) || !textWithin(b.Description, 4000) || b.ClientID == "":
		return "area_name, description, atau client_id kosong atau terlalu panjang"
	case b.Latitude == nil || b.Longitude == nil || *b.Latitude < -90 || *b.Latitude > 90 || *b.Longitude < -180 || *b.Longitude > 180:
		return "koordinat wajib diisi dalam rentang"
	case b.HazardID != "" && !uuidPattern.MatchString(b.HazardID):
		return "hazard_id harus UUID huruf kecil"
	}
	return ""
}

func textWithin(value string, limit int) bool {
	length := utf8.RuneCountInString(value)
	return length > 0 && length <= limit
}
