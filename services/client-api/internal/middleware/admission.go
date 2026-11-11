package middleware

import "sync"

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
type Admission struct {
	mu       sync.Mutex
	capacity int
	reserved int
	inFlight map[string]int
	total    int
}

func NewAdmission(capacity, reserved int) *Admission {
	return &Admission{capacity: capacity, reserved: reserved, inFlight: map[string]int{}}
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
		return a.capacity - a.reserved
	}
	return a.capacity
}

func (a *Admission) free(class string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.total--
	a.inFlight[class]--
}
