package freshness

import (
	"testing"
	"time"

	"example.com/akuanaktehat/sensor-adapter/internal/contract"
)

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

var start = time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)

func TestHealthyRightAfterFreshData(t *testing.T) {
	c := &clock{now: start}
	tracker := New(time.Minute, c.Now)

	tracker.Observe(start, []contract.Observation{{StationID: "a", ObservedAt: start}})

	if status := tracker.Status(false); status.State != Healthy {
		t.Fatalf("status %+v", status)
	}
}

func TestDegradedWhenOnlyOldDataArrives(t *testing.T) {
	c := &clock{now: start}
	tracker := New(time.Minute, c.Now)
	c.now = start.Add(2 * time.Minute)

	tracker.Observe(c.now, []contract.Observation{{StationID: "a", ObservedAt: start.Add(-time.Hour)}})

	status := tracker.Status(false)
	if status.State != Degraded || status.Reason != "data_stale" || !status.StaleSince.Equal(start) {
		t.Fatalf("status %+v", status)
	}
}

func TestDownWhenBreakerOpen(t *testing.T) {
	tracker := New(time.Minute, (&clock{now: start}).Now)

	status := tracker.Status(true)

	if status.State != Down || status.StaleSince.IsZero() {
		t.Fatalf("status %+v", status)
	}
}

func TestSilentStationIsListed(t *testing.T) {
	c := &clock{now: start}
	tracker := New(time.Minute, c.Now)
	tracker.Observe(start, []contract.Observation{{StationID: "a", ObservedAt: start}, {StationID: "b", ObservedAt: start}})
	c.now = start.Add(5 * time.Minute)

	tracker.Observe(c.now, []contract.Observation{{StationID: "a", ObservedAt: c.now}})

	status := tracker.Status(false)
	if status.State != Healthy || len(status.StaleStations) != 1 || status.StaleStations[0] != "b" {
		t.Fatalf("status %+v", status)
	}
}
