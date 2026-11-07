package audit

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"time"
)

// EventFilter selects HazardEvents by ingestion order, per Appendix A.
type EventFilter struct {
	Source string
	Since  *time.Time
	Limit  int
	After  *Cursor
}

// Cursor is the last (ingested_at, hazard_id) already returned.
type Cursor struct {
	IngestedAt time.Time `json:"i"`
	HazardID   string    `json:"h"`
}

// UnitEvents is one unit's answer: up to Limit+1 events ascending, or Err.
type UnitEvents struct {
	Unit   string
	Events []hazard.Event
	Err    error
}

// UnitRefIDs is one unit's source_ref_id values for a source, or Err.
type UnitRefIDs struct {
	Unit   string
	RefIDs []string
	Err    error
}

// Copy is one storage copy of a unit as seen by the platform.
type Copy struct {
	Node string `json:"node"`
	Unit string `json:"unit"`
	Role string `json:"role"`
}

// Presence says whether the owning unit holds a hazard, or that it could not tell.
type Presence int

const (
	Absent Presence = iota
	Present
	Unknown
)

// Store reads the units for the Audit API.
type Store interface {
	EventsPerUnit(ctx context.Context, filter EventFilter) []UnitEvents
	RefIDsPerUnit(ctx context.Context, source string) []UnitRefIDs
	OwnerOf(ctx context.Context, hazardID string) (string, Presence)
}

// Topology lists the live copies of a unit. complete is false when some copy is
// missing or not ready.
type Topology interface {
	Copies(ctx context.Context, unit string) (copies []Copy, complete bool, err error)
}
