package query

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
)

// UnitPage is what one storage unit returned for a list request. Err set means the
// unit did not answer in time, and the request becomes partial.
type UnitPage struct {
	Unit   string
	Events []hazard.Event
	Err    error
}

// Store reads hazards from every storage unit.
type Store interface {
	ListPerUnit(ctx context.Context, filter HazardFilter) []UnitPage
	Get(ctx context.Context, hazardID string) (hazard.Event, error)
	SourceStatuses(ctx context.Context) ([]SourceStatus, error)
}
