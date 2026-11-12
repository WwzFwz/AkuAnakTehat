// Package report holds Tim Lapangan field reports and the local spool that keeps
// them until Client API accepts them (docs/api/field-reports.md).
package report

import (
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Report is the body of POST /field-reports. ReportID is made before the first send
// and reused on every resend, so the receiver can drop duplicates.
type Report struct {
	ReportID    string  `json:"report_id"`
	ObservedAt  string  `json:"observed_at"`
	Category    string  `json:"category"`
	AreaName    string  `json:"area_name"`
	Latitude    float64 `json:"latitude"`
	Longitude   float64 `json:"longitude"`
	Description string  `json:"description"`
	HazardID    string  `json:"hazard_id,omitempty"`
}

// ErrInvalidReport wraps every validation failure.
var ErrInvalidReport = errors.New("invalid report")

var (
	categories = map[string]bool{"damage": true, "casualty": true, "evacuation": true, "logistics": true, "other": true}
	uuidShape  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// Validate applies the rules of the contract before anything is stored or sent.
func (r Report) Validate() error {
	switch {
	case !uuidShape.MatchString(r.ReportID):
		return fmt.Errorf("%w: report_id must be a UUID", ErrInvalidReport)
	case !categories[r.Category]:
		return fmt.Errorf("%w: category must be damage, casualty, evacuation, logistics, or other", ErrInvalidReport)
	case !between(len(strings.TrimSpace(r.AreaName)), 1, 200):
		return fmt.Errorf("%w: area name must have 1 to 200 characters", ErrInvalidReport)
	case !between(len(strings.TrimSpace(r.Description)), 1, 4000):
		return fmt.Errorf("%w: description must have 1 to 4000 characters", ErrInvalidReport)
	case r.Latitude < -90 || r.Latitude > 90 || r.Longitude < -180 || r.Longitude > 180:
		return fmt.Errorf("%w: latitude or longitude out of range", ErrInvalidReport)
	case r.HazardID != "" && !uuidShape.MatchString(r.HazardID):
		return fmt.Errorf("%w: hazard_id must be a UUID", ErrInvalidReport)
	}
	if _, err := time.Parse(time.RFC3339, r.ObservedAt); err != nil {
		return fmt.Errorf("%w: observed_at must be RFC 3339", ErrInvalidReport)
	}
	return nil
}

func between(n, low, high int) bool { return n >= low && n <= high }

// NewID returns a random version 4 UUID.
func NewID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
