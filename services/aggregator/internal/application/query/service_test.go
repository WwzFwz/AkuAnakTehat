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

func TestCompletePageHasEmptyUnavailableList(t *testing.T) {
	page, err := Service{Store: &fakeRepository{}}.List(context.Background(), HazardFilter{})

	if err != nil || page.UnavailableUnits == nil || len(page.Data) != 0 {
		t.Fatalf("err %v page %+v", err, page)
	}
}
