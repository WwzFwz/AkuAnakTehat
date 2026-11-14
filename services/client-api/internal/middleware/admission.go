package middleware

import (
	"sync"
	"time"
)

// Priority classes come from the token subject, as docs/api/token-http.md states.
// The values double as the class label of the admission metrics.
const (
	ClassField = "field-team"
	ClassOps   = "bnpb-ops"
	ClassMedia = "media"
)

// ClassOf maps a token subject to its class. An unknown subject gets the lowest
// priority, so a new client can never crowd out Tim Lapangan by default.
func ClassOf(subject string) string {
	switch subject {
	case ClassField, ClassOps:
		return subject
	}
	return ClassMedia
}

// Admission bounds the requests one instance serves at once. Media may only take a
// slot while more than reserved slots stay free, so under load Media is turned away
// first and Tim Lapangan and BNPB Ops keep the reserved slots.
//
// The slot count adapts to the Aggregator. A fixed capacity far above what the
// Aggregator can serve lets every request queue there until it times out; instead an
// overload signal cuts the limit and each success grows it back, so the excess is
// turned away with 429 at once. The limit never drops below the reserved slots, so
// Media loses its slots first.
type Admission struct {
	mu           sync.Mutex
	capacity     int
	reserved     int
	limit        float64
	lastDecrease time.Time
	now          func() time.Time
	inFlight     map[string]int
	total        int
}

const (
	// decreaseFactor is the share of the limit kept after an overload signal.
	decreaseFactor = 0.5
	// decreaseCooldown keeps a burst of timeouts from one overload from cutting the
	// limit many times over.
	decreaseCooldown = time.Second
)

func NewAdmission(capacity, reserved int) *Admission {
	return &Admission{capacity: capacity, reserved: reserved, limit: float64(capacity), now: time.Now, inFlight: map[string]int{}}
}

// Observe adjusts the limit after one Aggregator answer: overloaded for a timeout,
// 429, or 503, healthy for a success.
func (a *Admission) Observe(overloaded bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !overloaded {
		// One slot per limit answers, about one slot per round of full use. Growing
		// faster refills the slots Media just lost while the Aggregator is still full.
		a.limit = min(float64(a.capacity), a.limit+1/a.limit)
		return
	}
	now := a.now()
	if now.Sub(a.lastDecrease) < decreaseCooldown {
		return
	}
	a.lastDecrease = now
	a.limit = max(float64(a.reserved), a.limit*decreaseFactor)
}

// Limit is the current number of slots, for the admission metrics.
func (a *Admission) Limit() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return int(a.limit)
}

// Acquire takes a slot for one request of class. release frees it and may be called
// more than once.
func (a *Admission) Acquire(class string) (release func(), ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.total >= a.limitOf(class) {
		return nil, false
	}
	a.total++
	a.inFlight[class]++
	var once sync.Once
	return func() { once.Do(func() { a.free(class) }) }, true
}

// InFlight is the number of requests of class being served now.
func (a *Admission) InFlight(class string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.inFlight[class]
}

func (a *Admission) limitOf(class string) int {
	if class == ClassMedia {
		return int(a.limit) - a.reserved
	}
	return int(a.limit)
}

func (a *Admission) free(class string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.total--
	a.inFlight[class]--
}
