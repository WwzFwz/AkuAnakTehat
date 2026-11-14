package middleware

import (
	"sync"
	"time"
)

// maxClients bounds the limiter state; client IDs come from verified tokens only.
const maxClients = 1000

type bucket struct {
	tokens  float64
	updated time.Time
}

type rejection struct{ class, reason string }

// Limits admits a request when its class has a free slot and its client still has
// rate budget. Rate budget is per token subject, so all Media users share one bucket.
type Limits struct {
	mu          sync.Mutex
	clients     map[string]bucket
	rate, burst int
	admission   *Admission
	rejected    map[rejection]uint64
}

type RejectReason uint8

const (
	Allowed RejectReason = iota
	RateLimited
	ConcurrencyLimited
)

// String is the reason label of bnpb_admission_rejected_total.
func (r RejectReason) String() string {
	switch r {
	case RateLimited:
		return "rate_limited"
	case ConcurrencyLimited:
		return "overloaded"
	}
	return "allowed"
}

// Classes and RejectReasons list every label value the admission metrics can take.
var (
	Classes       = []string{ClassField, ClassOps, ClassMedia}
	RejectReasons = []string{RateLimited.String(), ConcurrencyLimited.String()}
)

func New(rate, burst int, admission *Admission) *Limits {
	return &Limits{clients: map[string]bucket{}, rate: rate, burst: burst, admission: admission,
		rejected: map[rejection]uint64{}}
}

func (l *Limits) Enter(id string) (func(), RejectReason) {
	class := ClassOf(id)
	release, ok := l.admission.Acquire(class)
	if !ok {
		return nil, l.reject(class, ConcurrencyLimited)
	}
	if !l.takeToken(id) {
		release()
		return nil, l.reject(class, RateLimited)
	}
	return release, Allowed
}

// Rejected is how many requests of class were turned away for reason so far.
func (l *Limits) Rejected(class, reason string) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rejected[rejection{class, reason}]
}

// InFlight is the number of requests of class being served now.
func (l *Limits) InFlight(class string) int { return l.admission.InFlight(class) }

// Limit is the number of request slots admitted now.
func (l *Limits) Limit() int { return l.admission.Limit() }

func (l *Limits) reject(class string, reason RejectReason) RejectReason {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rejected[rejection{class, reason.String()}]++
	return reason
}

// takeToken spends one token of the client's bucket, refilled at rate up to burst.
func (l *Limits) takeToken(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b, ok := l.clients[id]
	if !ok {
		if !l.makeRoom(now) {
			return false
		}
		b = bucket{tokens: float64(l.burst), updated: now}
	}
	b.tokens = min(float64(l.burst), b.tokens+now.Sub(b.updated).Seconds()*float64(l.rate))
	b.updated = now
	allowed := b.tokens >= 1
	if allowed {
		b.tokens--
	}
	l.clients[id] = b
	return allowed
}

// makeRoom forgets clients idle for a minute when the state is full, and reports
// whether a new client fits.
func (l *Limits) makeRoom(now time.Time) bool {
	if len(l.clients) < maxClients {
		return true
	}
	for k, v := range l.clients {
		if now.Sub(v.updated) > time.Minute {
			delete(l.clients, k)
		}
	}
	return len(l.clients) < maxClients
}
