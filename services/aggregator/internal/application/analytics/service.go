package analytics

import (
	"context"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"sort"
	"time"
)

// TypeTsunami counts SEISMIC events that carry tsunami warnings. It is shown on its
// own but not added to the total, because those events are already SEISMIC.
const TypeTsunami = "TSUNAMI"

const maxBuckets = 2000

var (
	ErrInvalidRange  = errors.New("invalid_range")
	ErrInvalidBucket = errors.New("invalid_bucket")
	ErrUnavailable   = errors.New("dependency_unavailable")
)

// Period selects occurred_at in [From, To). Nil bounds are open.
type Period struct {
	From, To *time.Time
	Bucket   string
}

// Count is one aggregated row from a unit.
type Count struct {
	HazardType string
	Severity   string
	Area       string
	Start      time.Time
	N          int
}

// UnitCounts is one unit's aggregates, or Err.
type UnitCounts struct {
	Unit     string
	Totals   []Count
	Series   []Count
	Severity []Count
	Areas    []Count
	Err      error
}

type Store interface {
	CountPerUnit(ctx context.Context, period Period) []UnitCounts
}

type Point struct {
	Start time.Time `json:"start"`
	Count int       `json:"count"`
}

type Series struct {
	HazardType string  `json:"hazard_type"`
	Points     []Point `json:"points"`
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

// Summary is the answer of /internal/analytics/summary.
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

type Service struct {
	Store Store
}

// Summarize adds up the aggregates of every unit. Nothing is cached, so the numbers
// match a direct count over the Audit API.
func (s Service) Summarize(ctx context.Context, period Period) (Summary, error) {
	if err := validate(&period); err != nil {
		return Summary{}, err
	}
	units := s.Store.CountPerUnit(ctx, period)
	summary := newSummary(period)
	answered := 0
	for _, unit := range units {
		if unit.Err != nil {
			summary.UnavailableUnits = append(summary.UnavailableUnits, unit.Unit)
			continue
		}
		answered++
		summary.add(unit)
	}
	if answered == 0 {
		return Summary{}, ErrUnavailable
	}
	summary.Partial = len(summary.UnavailableUnits) > 0
	summary.finish()
	return summary, nil
}

func validate(period *Period) error {
	if period.Bucket == "" {
		period.Bucket = "day"
	}
	width, ok := map[string]time.Duration{"hour": time.Hour, "day": 24 * time.Hour}[period.Bucket]
	if !ok {
		return ErrInvalidBucket
	}
	if period.From == nil || period.To == nil {
		return nil
	}
	if !period.To.After(*period.From) || period.To.Sub(*period.From)/width > maxBuckets {
		return ErrInvalidRange
	}
	return nil
}

func newSummary(period Period) Summary {
	totals := map[string]int{TypeTsunami: 0}
	for _, kind := range hazard.Types {
		totals[kind] = 0
	}
	return Summary{From: period.From, To: period.To, Bucket: period.Bucket, GeneratedAt: time.Now().UTC().Truncate(time.Second),
		Totals: totals, UnavailableUnits: []string{}}
}

func (s *Summary) add(unit UnitCounts) {
	for _, count := range unit.Totals {
		s.Totals[count.HazardType] += count.N
	}
	s.Series = addSeries(s.Series, unit.Series)
	s.BySeverity = addSeverity(s.BySeverity, unit.Severity)
	s.ByArea = addAreas(s.ByArea, unit.Areas)
}

func (s *Summary) finish() {
	for _, kind := range hazard.Types {
		s.Total += s.Totals[kind]
	}
	sort.Slice(s.Series, func(i, j int) bool { return s.Series[i].HazardType < s.Series[j].HazardType })
	for _, series := range s.Series {
		sort.Slice(series.Points, func(i, j int) bool { return series.Points[i].Start.Before(series.Points[j].Start) })
	}
	sort.Slice(s.BySeverity, func(i, j int) bool {
		a, b := s.BySeverity[i], s.BySeverity[j]
		return a.HazardType < b.HazardType || (a.HazardType == b.HazardType && a.Severity < b.Severity)
	})
	sort.SliceStable(s.ByArea, func(i, j int) bool { return s.ByArea[i].Count > s.ByArea[j].Count })
	if s.Series == nil {
		s.Series, s.BySeverity, s.ByArea = []Series{}, []SeverityCount{}, []AreaCount{}
	}
}
