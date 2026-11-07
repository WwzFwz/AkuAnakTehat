package health

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"
)

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

var start = time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)

func newTracker() (*Tracker, *clock) {
	c := &clock{now: start}
	return NewTracker(c.Now, Limits{StaleAfter: 90 * time.Second, DownAfter: 5 * time.Minute}), c
}

func TestHealthyWhileEventsArrive(t *testing.T) {
	tracker, c := newTracker()
	c.now = start.Add(60 * time.Second)

	tracker.Delivered()

	if s := tracker.Snapshot(); s.State != Healthy {
		t.Fatalf("snapshot %+v", s)
	}
}

func TestDegradedAfterSilence(t *testing.T) {
	tracker, c := newTracker()
	tracker.Failed("stream_ended")

	c.now = start.Add(2 * time.Minute)

	s := tracker.Snapshot()
	if s.State != Degraded || !s.StaleSince.Equal(start) || s.Reason != "stream_ended" {
		t.Fatalf("snapshot %+v", s)
	}
}

func TestDownAfterLongSilence(t *testing.T) {
	tracker, c := newTracker()

	c.now = start.Add(6 * time.Minute)

	if s := tracker.Snapshot(); s.State != Down || s.Reason != "no_events" {
		t.Fatalf("snapshot %+v", s)
	}
}

func TestRejectedTokenIsDownAtOnce(t *testing.T) {
	tracker, _ := newTracker()

	tracker.Failed("unauthorized")

	if s := tracker.Snapshot(); s.State != Down || s.Reason != "unauthorized" {
		t.Fatalf("snapshot %+v", s)
	}
}

type memorySender struct{ bodies []map[string]string }

func (m *memorySender) SendStatus(_ context.Context, body []byte, _ time.Time) error {
	var decoded map[string]string
	_ = json.Unmarshal(body, &decoded)
	m.bodies = append(m.bodies, decoded)
	return nil
}

func newReporter() (*Reporter, *Tracker, *clock, *memorySender) {
	tracker, c := newTracker()
	sender := &memorySender{}
	return &Reporter{Tracker: tracker, Sender: sender, Interval: 30 * time.Second, Check: time.Second, Now: c.Now,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, tracker, c, sender
}

func TestReporterSendsOnlyOnChangeOrInterval(t *testing.T) {
	reporter, _, c, sender := newReporter()
	reporter.Tick(context.Background())
	c.now = start.Add(10 * time.Second)

	reporter.Tick(context.Background())

	if len(sender.bodies) != 1 || sender.bodies[0]["status"] != Healthy || sender.bodies[0]["source"] != "SATELIT" {
		t.Fatalf("bodies %+v", sender.bodies)
	}
}

func TestReporterSendsChangeWithStaleSince(t *testing.T) {
	reporter, tracker, c, sender := newReporter()
	reporter.Tick(context.Background())
	tracker.Failed("unauthorized")
	c.now = start.Add(5 * time.Second)

	reporter.Tick(context.Background())

	last := sender.bodies[len(sender.bodies)-1]
	if last["status"] != Down || last["stale_since"] == "" || last["reason"] != "unauthorized" {
		t.Fatalf("body %+v", last)
	}
}

func TestReporterRepeatsAfterInterval(t *testing.T) {
	reporter, _, c, sender := newReporter()
	reporter.Tick(context.Background())
	c.now = start.Add(31 * time.Second)

	reporter.Tick(context.Background())

	if len(sender.bodies) != 2 {
		t.Fatalf("bodies %d", len(sender.bodies))
	}
}
