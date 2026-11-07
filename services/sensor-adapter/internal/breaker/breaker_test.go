package breaker

import (
	"testing"
	"time"
)

type fakeClock struct{ now time.Time }

func (f *fakeClock) Now() time.Time { return f.now }

func newBreaker() (*Breaker, *fakeClock) {
	clock := &fakeClock{now: time.Unix(0, 0)}
	return New(Settings{FailureThreshold: 3, OpenMin: 5 * time.Second, OpenMax: 60 * time.Second,
		Jitter: func() float64 { return 0.5 }, Now: clock.Now}), clock
}

func failTimes(b *Breaker, n int) {
	for i := 0; i < n; i++ {
		b.Failure()
	}
}

func TestBreakerOpensAfterThresholdFailures(t *testing.T) {
	b, _ := newBreaker()

	failTimes(b, 3)

	if b.Allow() || b.Read().State != Open {
		t.Fatalf("state %v", b.Read().State)
	}
}

func TestBreakerStaysClosedBelowThreshold(t *testing.T) {
	b, _ := newBreaker()

	failTimes(b, 2)

	if !b.Allow() {
		t.Fatal("breaker refused below threshold")
	}
}

func TestHalfOpenLetsExactlyOneProbeThrough(t *testing.T) {
	b, clock := newBreaker()
	failTimes(b, 3)
	clock.now = clock.now.Add(6 * time.Second)

	first, second := b.Allow(), b.Allow()

	if !first || second || b.Read().State != HalfOpen {
		t.Fatalf("first %v second %v", first, second)
	}
}

func TestFailedProbeDoublesOpenTime(t *testing.T) {
	b, clock := newBreaker()
	failTimes(b, 3)
	clock.now = clock.now.Add(6 * time.Second)
	b.Allow()

	b.Failure()

	want := clock.now.Add(10 * time.Second)
	if got := b.Read().OpenUntil; !got.Equal(want) {
		t.Fatalf("open until %v want %v", got, want)
	}
}

func TestSuccessfulProbeCloses(t *testing.T) {
	b, clock := newBreaker()
	failTimes(b, 3)
	clock.now = clock.now.Add(6 * time.Second)
	b.Allow()

	b.Success()

	if b.Read().State != Closed || !b.Allow() {
		t.Fatalf("state %v", b.Read().State)
	}
}

func TestOpenTimeNeverExceedsMax(t *testing.T) {
	b, clock := newBreaker()
	failTimes(b, 3)
	for i := 0; i < 10; i++ {
		clock.now = b.Read().OpenUntil
		b.Allow()
		b.Failure()
	}

	wait := b.Read().OpenUntil.Sub(clock.now)

	if wait > 60*time.Second {
		t.Fatalf("wait %v", wait)
	}
}

func TestHoldRefusesCallsForRetryAfter(t *testing.T) {
	b, clock := newBreaker()

	b.Hold(3 * time.Second)

	refused := !b.Allow()
	clock.now = clock.now.Add(4 * time.Second)
	if !refused || !b.Allow() {
		t.Fatal("hold not respected")
	}
}
