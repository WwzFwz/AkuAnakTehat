package application

import (
	"context"
	"errors"
	"regexp"
	"time"
	"unicode/utf8"
)

// ErrInvalidReport means the body breaks docs/api/field-reports.md.
var ErrInvalidReport = errors.New("invalid_report")

// FieldReport is the body of POST /field-reports, plus who sent it and when.
type FieldReport struct {
	ReportID    string    `json:"report_id"`
	ObservedAt  time.Time `json:"observed_at"`
	Category    string    `json:"category"`
	AreaName    string    `json:"area_name"`
	Latitude    *float64  `json:"latitude"`
	Longitude   *float64  `json:"longitude"`
	Description string    `json:"description"`
	HazardID    string    `json:"hazard_id,omitempty"`
	ClientID    string    `json:"client_id"`
	ReceivedAt  time.Time `json:"received_at"`
}

// ReportPublisher returns only after Kafka acknowledged the report on every in-sync replica.
type ReportPublisher interface {
	Publish(ctx context.Context, report FieldReport, correlationID string) error
}

var (
	reportID   = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	categories = map[string]bool{"damage": true, "casualty": true, "evacuation": true, "logistics": true, "other": true}
)

// maxClockAhead tolerates field devices whose clock runs a little fast.
const maxClockAhead = 5 * time.Minute

// Validate checks a report as received at now.
func (r FieldReport) Validate(now time.Time) error {
	switch {
	case !reportID.MatchString(r.ReportID):
		return ErrInvalidReport
	case r.ObservedAt.IsZero() || r.ObservedAt.After(now.Add(maxClockAhead)):
		return ErrInvalidReport
	case !categories[r.Category] || !within(r.AreaName, 200) || !within(r.Description, 4000):
		return ErrInvalidReport
	case r.Latitude == nil || r.Longitude == nil || *r.Latitude < -90 || *r.Latitude > 90 || *r.Longitude < -180 || *r.Longitude > 180:
		return ErrInvalidReport
	case r.HazardID != "" && !reportID.MatchString(r.HazardID):
		return ErrInvalidReport
	}
	return nil
}

func within(text string, limit int) bool {
	length := utf8.RuneCountInString(text)
	return length > 0 && length <= limit
}
