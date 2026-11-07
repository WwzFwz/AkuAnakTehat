// Package freshness decides whether Sensor Pantai is healthy from the age of its
// data, not from its own health endpoint: a sensor can answer 200 with stale data.
package freshness

import (
	"sort"
	"sync"
	"time"

	"example.com/akuanaktehat/sensor-adapter/internal/contract"
)

// Source status values of docs/api/topics.md (source_status).
const (
	Healthy  = "HEALTHY"
	Degraded = "DEGRADED"
	Down     = "DOWN"
)

// Status is the answer for source_status and /status.
type Status struct {
	State         string    `json:"status"`
	Reason        string    `json:"reason,omitempty"`
	StaleSince    time.Time `json:"stale_since,omitempty"`
	LastFreshAt   time.Time `json:"last_fresh_at"`
	StaleStations []string  `json:"stale_stations"`
}

// Tracker remembers when fresh data last arrived. Fresh means at least one valid
// observation no older than StaleAfter by the sensor's own clock (generated_at).
type Tracker struct {
	mu          sync.Mutex
	staleAfter  time.Duration
	now         func() time.Time
	lastFresh   time.Time
	newest      map[string]time.Time
	generatedAt time.Time
}

// New starts as if data had just arrived, giving the sensor one StaleAfter of grace.
func New(staleAfter time.Duration, now func() time.Time) *Tracker {
	return &Tracker{staleAfter: staleAfter, now: now, lastFresh: now(), newest: map[string]time.Time{}}
}

// Observe records one successful page.
func (t *Tracker) Observe(generatedAt time.Time, observations []contract.Observation) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if generatedAt.IsZero() {
		generatedAt = t.now()
	}
	t.generatedAt = generatedAt
	for _, obs := range observations {
		if obs.ObservedAt.After(t.newest[obs.StationID]) {
			t.newest[obs.StationID] = obs.ObservedAt
		}
		if !obs.ObservedAt.Before(generatedAt.Add(-t.staleAfter)) {
			t.lastFresh = t.now()
		}
	}
}

// Status combines the breaker with data age. An open breaker means DOWN.
func (t *Tracker) Status(breakerOpen bool) Status {
	t.mu.Lock()
	defer t.mu.Unlock()
	status := Status{State: Healthy, LastFreshAt: t.lastFresh, StaleStations: t.staleStations()}
	switch {
	case breakerOpen:
		status.State, status.Reason, status.StaleSince = Down, "breaker_open", t.lastFresh
	case t.now().Sub(t.lastFresh) > t.staleAfter:
		status.State, status.Reason, status.StaleSince = Degraded, "data_stale", t.lastFresh
	}
	return status
}

// Age is the time since fresh data last arrived, for bnpb_sensor_data_age_seconds.
func (t *Tracker) Age() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.now().Sub(t.lastFresh)
}

func (t *Tracker) staleStations() []string {
	stale := []string{}
	for station, newest := range t.newest {
		if newest.Before(t.generatedAt.Add(-t.staleAfter)) {
			stale = append(stale, station)
		}
	}
	sort.Strings(stale)
	return stale
}
