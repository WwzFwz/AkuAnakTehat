package query

import (
	"context"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"testing"
	"time"
)

func event(id string, minute int) hazard.Event {
	return hazard.Event{ID: id, OccurredAt: time.Date(2026, 11, 14, 0, minute, 0, 0, time.UTC)}
}

func TestListMergesUnitsInGlobalOrder(t *testing.T) {
	store := &fakeRepository{pages: []UnitPage{
		{Unit: "shard-1", Events: []hazard.Event{event("00000000-0000-0000-0000-00000000000a", 9), event("00000000-0000-0000-0000-00000000000b", 3)}},
		{Unit: "shard-2", Events: []hazard.Event{event("00000000-0000-0000-0000-00000000000c", 7), event("00000000-0000-0000-0000-00000000000d", 5)}},
	}}

	page, err := Service{Store: store}.List(context.Background(), HazardFilter{Limit: 3})

	if err != nil || len(page.Data) != 3 || page.NextCursor == "" || page.Partial {
		t.Fatalf("err %v page %+v", err, page)
	}
	got := []string{page.Data[0].ID[35:], page.Data[1].ID[35:], page.Data[2].ID[35:]}
	if got[0] != "a" || got[1] != "c" || got[2] != "d" {
		t.Fatalf("order %v", got)
	}
}

func TestListMarksMissingUnitInsteadOfFailing(t *testing.T) {
	store := &fakeRepository{pages: []UnitPage{
		{Unit: "shard-1", Events: []hazard.Event{event("00000000-0000-0000-0000-00000000000a", 9)}},
		{Unit: "shard-2", Err: context.DeadlineExceeded},
	}}

	page, err := Service{Store: store}.List(context.Background(), HazardFilter{})

	if err != nil || !page.Partial || len(page.UnavailableUnits) != 1 || page.UnavailableUnits[0] != "shard-2" {
		t.Fatalf("err %v page %+v", err, page)
	}
}

func TestListFailsOnlyWhenNoUnitAnswers(t *testing.T) {
	store := &fakeRepository{pages: []UnitPage{{Unit: "shard-1", Err: context.DeadlineExceeded}}}

	_, err := Service{Store: store}.List(context.Background(), HazardFilter{})

	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
}

// statusesFirstRepository answers hazards only after the source statuses are being
// read, so a service that reads them one after the other times out instead.
type statusesFirstRepository struct {
	fakeRepository
	statusesRead chan struct{}
}

func (r *statusesFirstRepository) waitForStatuses() bool {
	select {
	case <-r.statusesRead:
		return true
	case <-time.After(2 * time.Second):
		return false
	}
}

func (r *statusesFirstRepository) ListPerUnit(ctx context.Context, filter HazardFilter) []UnitPage {
	if !r.waitForStatuses() {
		return []UnitPage{{Unit: "shard-1", Err: context.DeadlineExceeded}}
	}
	return r.fakeRepository.ListPerUnit(ctx, filter)
}

func (r *statusesFirstRepository) Get(context.Context, string) (hazard.Event, error) {
	if !r.waitForStatuses() {
		return hazard.Event{}, context.DeadlineExceeded
	}
	return hazard.Event{Type: "EARTHQUAKE"}, nil
}

func (r *statusesFirstRepository) SourceStatuses(context.Context) ([]SourceStatus, error) {
	close(r.statusesRead)
	return []SourceStatus{{Source: "BMKG", Status: "HEALTHY"}}, nil
}

func TestListReadsSourceStatusesAlongsideHazards(t *testing.T) {
	store := &statusesFirstRepository{statusesRead: make(chan struct{})}

	page, err := Service{Store: store}.List(context.Background(), HazardFilter{})

	if err != nil || len(page.Sources) != 1 || page.Sources[0].Source != "BMKG" {
		t.Fatalf("err %v page %+v", err, page)
	}
}

func TestGetReadsSourceStatusesAlongsideTheHazard(t *testing.T) {
	store := &statusesFirstRepository{statusesRead: make(chan struct{})}

	detail, err := Service{Store: store}.Get(context.Background(), "00000000-0000-0000-0000-00000000000a")

	if err != nil || len(detail.Sources) != 1 {
		t.Fatalf("err %v detail %+v", err, detail)
	}
}

func TestCompletePageHasEmptyUnavailableList(t *testing.T) {
	page, err := Service{Store: &fakeRepository{}}.List(context.Background(), HazardFilter{})

	if err != nil || page.UnavailableUnits == nil || len(page.Data) != 0 {
		t.Fatalf("err %v page %+v", err, page)
	}
}
