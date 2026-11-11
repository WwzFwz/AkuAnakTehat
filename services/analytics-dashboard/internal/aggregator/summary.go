// Package aggregator reads the analytics summary of docs/api/analytics.md. The types
// are a copy of that contract, kept in this module so it builds on its own.
package aggregator

import (
	"net/url"
	"time"
)

// Hazard types of the summary. TSUNAMI counts SEISMIC events that carry tsunami
// warnings, so it is part of SEISMIC and never added to the total.
const (
	TypeSeismic  = "SEISMIC"
	TypeTsunami  = "TSUNAMI"
	TypeVolcanic = "VOLCANIC"
	TypeWildfire = "WILDFIRE"
	TypeCoastal  = "COASTAL"
)

const (
	BucketHour = "hour"
	BucketDay  = "day"
)

// Period limits occurred_at to [From, To); a nil end leaves that side open.
type Period struct {
	From, To *time.Time
	Bucket   string
}

type Summary struct {
	From             *time.Time      `json:"from"`
	To               *time.Time      `json:"to"`
	Bucket           string          `json:"bucket"`
	GeneratedAt      time.Time       `json:"generated_at"`
	Total            int             `json:"total"`
	Totals           map[string]int  `json:"totals"`
	Series           []Series        `json:"series"`
	BySeverity       []SeverityCount `json:"by_severity"`
	ByArea           []AreaCount     `json:"by_area"`
	Partial          bool            `json:"partial"`
	UnavailableUnits []string        `json:"unavailable_units"`
}

type Series struct {
	HazardType string  `json:"hazard_type"`
	Points     []Point `json:"points"`
}

type Point struct {
	Start time.Time `json:"start"`
	Count int       `json:"count"`
}

type SeverityCount struct {
	HazardType string `json:"hazard_type"`
	Severity   string `json:"severity"`
	Count      int    `json:"count"`
}

type AreaCount struct {
	Area       string `json:"area_name"`
	HazardType string `json:"hazard_type"`
	Count      int    `json:"count"`
}

func (p Period) query() url.Values {
	values := url.Values{}
	if p.From != nil {
		values.Set("from", p.From.UTC().Format(time.RFC3339))
	}
	if p.To != nil {
		values.Set("to", p.To.UTC().Format(time.RFC3339))
	}
	if p.Bucket != "" {
		values.Set("bucket", p.Bucket)
	}
	return values
}
