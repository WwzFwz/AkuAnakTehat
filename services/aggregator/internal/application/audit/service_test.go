package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"testing"
	"time"
)

type fakeStore struct {
	units    []UnitEvents
	presence Presence
}

func (f fakeStore) EventsPerUnit(context.Context, EventFilter) []UnitEvents { return f.units }
func (f fakeStore) RefIDsPerUnit(context.Context, string) []UnitRefIDs      { return nil }
func (f fakeStore) OwnerOf(context.Context, string) (string, Presence)      { return "shard-2", f.presence }

type fakeTopology struct{}

func (fakeTopology) Copies(context.Context, string) ([]Copy, bool, error) {
	return []Copy{{Node: "node-b", Unit: "shard-2", Role: "primary"}}, true, nil
}

func at(second int, suffix string) hazard.Event {
	return hazard.Event{ID: "00000000-0000-0000-0000-00000000000" + suffix, IngestedAt: time.Date(2026, 11, 14, 0, 0, second, 0, time.UTC)}
}

func TestChecksumSortsByByteOrder(t *testing.T) {
	expected := sha256.Sum256([]byte("B\na\nb"))

	sum, count := ChecksumOf([]string{"b", "a", "B"})

	if count != 3 || sum != hex.EncodeToString(expected[:]) {
		t.Fatalf("sum %s count %d", sum, count)
	}
}

func TestChecksumOfNothingIsHashOfEmptyString(t *testing.T) {
	sum, count := ChecksumOf(nil)

	if count != 0 || sum != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("sum %s count %d", sum, count)
	}
}

func TestEventsMergeAscendingAndFlagMissingUnit(t *testing.T) {
	store := fakeStore{units: []UnitEvents{
		{Unit: "shard-1", Events: []hazard.Event{at(1, "a"), at(5, "b")}},
		{Unit: "shard-2", Err: context.DeadlineExceeded},
		{Unit: "shard-3", Events: []hazard.Event{at(3, "c")}},
	}}

	page, err := Service{Store: store}.Events(context.Background(), EventFilter{Limit: 2})

	if err != nil || len(page.Items) != 2 || page.Items[1].ID[35:] != "c" || page.NextCursor == nil {
		t.Fatalf("err %v page %+v", err, page)
	}
	if !page.Partial || page.UnavailableUnits[0] != "shard-2" {
		t.Fatalf("completeness %+v", page.Completeness)
	}
}

func TestLastPageHasNullCursorAndEmptyUnits(t *testing.T) {
	store := fakeStore{units: []UnitEvents{{Unit: "shard-1", Events: []hazard.Event{at(1, "a")}}}}

	page, err := Service{Store: store}.Events(context.Background(), EventFilter{})

	if err != nil || page.NextCursor != nil || page.Partial || page.UnavailableUnits == nil {
		t.Fatalf("err %v page %+v", err, page)
	}
}

func TestEventsRejectLimitAboveMaximum(t *testing.T) {
	_, err := Service{Store: fakeStore{}}.Events(context.Background(), EventFilter{Limit: 1001})

	if !errors.Is(err, ErrBadRequest) {
		t.Fatalf("got %v", err)
	}
}

func TestLocationOfMissingHazardIsNotFound(t *testing.T) {
	_, err := Service{Store: fakeStore{presence: Absent}, Topology: fakeTopology{}}.Location(context.Background(), "x")

	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestLocationOfUnreachableUnitIsPartial(t *testing.T) {
	report, err := Service{Store: fakeStore{presence: Unknown}, Topology: fakeTopology{}}.Location(context.Background(), "x")

	if err != nil || !report.Partial || len(report.Locations) != 1 {
		t.Fatalf("err %v report %+v", err, report)
	}
}

func TestCursorRoundTrip(t *testing.T) {
	cursor := Cursor{IngestedAt: time.Date(2026, 11, 14, 0, 0, 0, 123000, time.UTC), HazardID: "e8d1426d-ef8c-584d-b474-9de17e748810"}

	decoded, err := DecodeCursor(EncodeCursor(cursor))

	if err != nil || decoded != cursor {
		t.Fatalf("err %v decoded %+v", err, decoded)
	}
}
