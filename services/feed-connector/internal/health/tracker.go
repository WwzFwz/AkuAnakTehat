// Package health decides the status of the Feed Satelit from what the relay sees, and
// reports it to the Aggregator as source_status (docs/api/topics.md).
package health

import (
	"sync"
	"time"
)

// Source status values of docs/api/topics.md.
const (
	Healthy  = "HEALTHY"
	Degraded = "DEGRADED"
	Down     = "DOWN"
)

// reasonUnauthorized is the relay's reconnect reason for a rejected token.
const reasonUnauthorized = "unauthorized"

// Snapshot is one status reading.
type Snapshot struct {
	State      string
	StaleSince time.Time
	Reason     string
}

// Tracker is safe for concurrent use: the relay writes it and the reporter reads it.
// Heartbeats count as events, so a quiet feed between satellite passes stays healthy.
type Tracker struct {
	mu         sync.Mutex
	now        func() time.Time
	staleAfter time.Duration
	downAfter  time.Duration
	lastEvent  time.Time
	reason     string
	rejected   bool
}

// Limits say when silence becomes DEGRADED and then DOWN.
type Limits struct {
	StaleAfter time.Duration
	DownAfter  time.Duration
}

// NewTracker starts as if an event had just arrived, giving the feed one StaleAfter of grace.
func NewTracker(now func() time.Time, limits Limits) *Tracker {
	return &Tracker{now: now, staleAfter: limits.StaleAfter, downAfter: limits.DownAfter, lastEvent: now()}
}

// Delivered records that events reached Kafka.
func (t *Tracker) Delivered() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lastEvent, t.reason, t.rejected = t.now(), "", false
}

// Failed records why a connection ended.
func (t *Tracker) Failed(reason string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.reason = reason
	t.rejected = reason == reasonUnauthorized
}

// Snapshot reads the status. A rejected token is DOWN at once, because waiting
// will not fix it; otherwise the status follows the time since the last event.
func (t *Tracker) Snapshot() Snapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	silence := t.now().Sub(t.lastEvent)
	switch {
	case t.rejected:
		return Snapshot{State: Down, StaleSince: t.lastEvent, Reason: reasonUnauthorized}
	case silence > t.downAfter:
		return Snapshot{State: Down, StaleSince: t.lastEvent, Reason: t.reasonOr("no_events")}
	case silence > t.staleAfter:
		return Snapshot{State: Degraded, StaleSince: t.lastEvent, Reason: t.reasonOr("no_events")}
	}
	return Snapshot{State: Healthy}
}

func (t *Tracker) reasonOr(fallback string) string {
	if t.reason != "" {
		return t.reason
	}
	return fallback
}
