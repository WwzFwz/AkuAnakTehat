package middleware

import (
	"sync"
	"time"
)

type bucket struct {
	tokens  float64
	updated time.Time
}

// Limits admits a request when its class has a free slot and its client still has
// rate budget. Rate budget is per token subject, so all Media users share one bucket.
type Limits struct {
	mu          sync.Mutex
	clients     map[string]bucket
	rate, burst int
	admission   *Admission
}

type RejectReason uint8

const (
	Allowed RejectReason = iota
	RateLimited
	ConcurrencyLimited
)

func New(rate, burst int, admission *Admission) *Limits {
	return &Limits{clients: map[string]bucket{}, rate: rate, burst: burst, admission: admission}
}

func (l *Limits) Enter(id string) (func(), RejectReason) {
	release, ok := l.admission.Acquire(ClassOf(id))
	if !ok {
		return nil, ConcurrencyLimited
	}

	l.mu.Lock()
	now := time.Now()
	b, ok := l.clients[id]
	if !ok {
		if len(l.clients) >= 1000 {
			for k, v := range l.clients {
				if now.Sub(v.updated) > time.Minute {
					delete(l.clients, k)
				}
			}
			if len(l.clients) >= 1000 {
				l.mu.Unlock()
				release()
				return nil, RateLimited
			}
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
	l.mu.Unlock()
	if !allowed {
		release()
		return nil, RateLimited
	}
	return release, Allowed
}
