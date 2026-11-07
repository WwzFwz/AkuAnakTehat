package query

import (
	"context"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"fmt"
)

type Service struct {
	Store Store
}

// List reads every unit and returns one page in global order. Units that do not
// answer make the page partial instead of failing it.
func (s Service) List(ctx context.Context, filter HazardFilter) (HazardPage, error) {
	normalized, err := filter.Normalize()
	if err != nil {
		return HazardPage{}, err
	}
	pages := s.Store.ListPerUnit(ctx, normalized)
	unavailable := UnavailableUnits(pages)
	if len(unavailable) == len(pages) {
		return HazardPage{}, fmt.Errorf("%w: no unit answered", ErrUnavailable)
	}
	page, err := pageOf(MergeNewest(pages, normalized.Limit+1), normalized.Limit)
	if err != nil {
		return HazardPage{}, err
	}
	page.Partial, page.UnavailableUnits = len(unavailable) > 0, unavailable
	page.Sources = s.sourcesFor(ctx, normalized.Type)
	return page, nil
}

// pageOf cuts merged events to limit and to the response byte budget.
func pageOf(merged []hazard.Event, limit int) (HazardPage, error) {
	page := HazardPage{Data: make([]hazard.Event, 0, min(len(merged), limit))}
	size := 1024
	for _, event := range merged {
		encoded, err := json.Marshal(event)
		if err != nil {
			return HazardPage{}, err
		}
		if len(page.Data) == limit || size+len(encoded)+1 > hazard.MaxPageBytes {
			break
		}
		size += len(encoded) + 1
		page.Data = append(page.Data, event)
	}
	if len(merged) > 0 && len(page.Data) == 0 {
		return HazardPage{}, errors.New("stored_hazard_exceeds_response_limit")
	}
	if len(page.Data) < len(merged) {
		last := page.Data[len(page.Data)-1]
		cursor, err := EncodeCursor(Cursor{OccurredAt: last.OccurredAt, HazardID: last.ID})
		page.NextCursor = cursor
		return page, err
	}
	return page, nil
}

// Get reads one hazard from its owning unit.
func (s Service) Get(ctx context.Context, id string) (HazardDetail, error) {
	if !ValidHazardID(id) {
		return HazardDetail{}, ErrNotFound
	}
	event, err := s.Store.Get(ctx, id)
	if err != nil {
		return HazardDetail{}, classify(err)
	}
	return HazardDetail{Event: event, Sources: s.sourcesFor(ctx, event.Type)}, nil
}

// sourcesFor is best effort: freshness metadata must never hide data that was read.
func (s Service) sourcesFor(ctx context.Context, hazardType string) []SourceStatus {
	statuses, err := s.Store.SourceStatuses(ctx)
	if err != nil {
		return []SourceStatus{}
	}
	wanted := hazard.SourceOf(hazardType)
	result := []SourceStatus{}
	for _, status := range statuses {
		if wanted == "" || status.Source == wanted {
			result = append(result, status)
		}
	}
	return result
}

func classify(err error) error {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrUnitUnavailable), errors.Is(err, ErrUnavailable),
		errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return fmt.Errorf("%w: %v", ErrUnavailable, err)
}
