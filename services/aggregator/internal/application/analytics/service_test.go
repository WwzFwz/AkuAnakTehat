package analytics

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeStore struct{ units []UnitCounts }

func (f fakeStore) CountPerUnit(context.Context, Period) []UnitCounts { return f.units }

var day = time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)

func TestSummarizeAddsUnitsAndKeepsTsunamiOutOfTotal(t *testing.T) {
	store := fakeStore{units: []UnitCounts{
		{Unit: "shard-1", Totals: []Count{{HazardType: "SEISMIC", N: 3}, {HazardType: "TSUNAMI", N: 1}},
			Series: []Count{{HazardType: "SEISMIC", Start: day, N: 3}}, Areas: []Count{{Area: "Jawa", HazardType: "SEISMIC", N: 3}}},
		{Unit: "shard-2", Totals: []Count{{HazardType: "SEISMIC", N: 2}, {HazardType: "WILDFIRE", N: 4}},
			Series: []Count{{HazardType: "SEISMIC", Start: day, N: 2}}, Areas: []Count{{Area: "Jawa", HazardType: "SEISMIC", N: 2}}},
	}}

	summary, err := Service{Store: store}.Summarize(context.Background(), Period{})

	if err != nil || summary.Total != 9 || summary.Totals["SEISMIC"] != 5 || summary.Totals["TSUNAMI"] != 1 {
		t.Fatalf("err %v summary %+v", err, summary)
	}
	if summary.Series[0].Points[0].Count != 5 || summary.ByArea[0].Count != 5 || summary.Partial {
		t.Fatalf("series %+v areas %+v", summary.Series, summary.ByArea)
	}
}

func TestSummarizeMarksMissingUnit(t *testing.T) {
	store := fakeStore{units: []UnitCounts{{Unit: "shard-1"}, {Unit: "shard-2", Err: context.DeadlineExceeded}}}

	summary, err := Service{Store: store}.Summarize(context.Background(), Period{})

	if err != nil || !summary.Partial || summary.UnavailableUnits[0] != "shard-2" {
		t.Fatalf("err %v summary %+v", err, summary)
	}
}

func TestSummarizeRejectsTooManyBuckets(t *testing.T) {
	from, to := day, day.Add(2001*time.Hour)

	_, err := Service{Store: fakeStore{}}.Summarize(context.Background(), Period{From: &from, To: &to, Bucket: "hour"})

	if !errors.Is(err, ErrInvalidRange) {
		t.Fatalf("got %v", err)
	}
}
