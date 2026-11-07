package query

import (
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"time"
)

type SourceStatus struct {
	Source     string     `json:"source"`
	Status     string     `json:"status"`
	StaleSince *time.Time `json:"stale_since,omitempty"`
}

// HazardPage is one page of a cross-unit list. Partial means at least one unit did not answer.
type HazardPage struct {
	Data             []hazard.Event `json:"data"`
	NextCursor       string         `json:"next_cursor,omitempty"`
	Sources          []SourceStatus `json:"sources"`
	Partial          bool           `json:"partial"`
	UnavailableUnits []string       `json:"unavailable_units"`
}

// HazardDetail preserves the hazard fields and adds the same source metadata as a list.
type HazardDetail struct {
	hazard.Event
	Sources []SourceStatus `json:"sources"`
}
