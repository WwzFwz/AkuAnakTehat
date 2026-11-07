// Package breaker stops calls to Sensor Pantai while it keeps failing, so a sick
// sensor receives a trickle of probes instead of a retry storm.
package breaker

import (
	"sync"
	"time"
)

// State is the gauge value of bnpb_sensor_breaker_state.
type State int

// Breaker states.
const (
	Closed   State = 0
	HalfOpen State = 1
	Open     State = 2
)

// Settings come from validated config.
type Settings struct {
	FailureThreshold int
	OpenMin, OpenMax time.Duration
	// Jitter returns a value in [0, 1); the open time is spread by plus or minus 20%.
	Jitter func() float64
	Now    func() time.Time
}

// Breaker is safe for concurrent use: the poller changes it and /status reads it.
type Breaker struct {
	mu        sync.Mutex
	settings  Settings
	state     State
	failures  int
	openFor   time.Duration
	openUntil time.Time
	probing   bool
}

// New starts closed.
func New(settings Settings) *Breaker { return &Breaker{settings: settings, openFor: settings.OpenMin} }

// Allow reports whether a call may go out now. In half-open exactly one probe is let
// through; every other caller is refused until that probe reports back.
func (b *Breaker) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == Open && !b.settings.Now().Before(b.openUntil) {
		b.state = HalfOpen
	}
	switch b.state {
	case Closed:
		return true
	case HalfOpen:
		if b.probing {
			return false
		}
		b.probing = true
		return true
	}
	return false
}

// Success closes the breaker and forgets past failures.
func (b *Breaker) Success() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state, b.failures, b.probing, b.openFor = Closed, 0, false, b.settings.OpenMin
}

// Failure counts a failed call. A failed probe reopens with twice the wait.
func (b *Breaker) Failure() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures++
	switch {
	case b.state == HalfOpen:
		b.openFor = min(b.openFor*2, b.settings.OpenMax)
		b.open()
	case b.state == Closed && b.failures >= b.settings.FailureThreshold:
		b.open()
	}
}

// Hold opens the breaker for at least wait, for a Retry-After from the sensor.
func (b *Breaker) Hold(wait time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	until := b.settings.Now().Add(wait)
	if until.After(b.openUntil) {
		b.state, b.openUntil, b.probing = Open, until, false
	}
}

func (b *Breaker) open() {
	spread := 0.8 + 0.4*b.settings.Jitter()
	b.state, b.probing = Open, false
	b.openUntil = b.settings.Now().Add(time.Duration(float64(b.openFor) * spread))
}

// Snapshot is what /status shows.
type Snapshot struct {
	State     State
	OpenUntil time.Time
	Failures  int
}

// Read returns the current state without changing it.
func (b *Breaker) Read() Snapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	return Snapshot{State: b.state, OpenUntil: b.openUntil, Failures: b.failures}
}

// Name is the readable form of a state.
func (s State) Name() string {
	return [...]string{"closed", "half_open", "open"}[s]
}
