package poller

import (
	"context"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"log/slog"
	"math/rand/v2"
	"time"
)

// Endpoint is one source URL with its own circuit breaker.
type Endpoint struct {
	Name    string
	Fetch   FetchFunc
	Breaker Breaker
}

// Observer receives the outcome of each cycle, for metrics.
type Observer func(source, outcome string)

// Worker polls one source while this instance is its leader.
type Worker struct {
	Source    string
	Endpoints []*Endpoint
	Publisher FencedPublisher
	Positions Positions
	Interval  time.Duration
	Overlap   time.Duration
	Logger    *slog.Logger
	Observe   Observer
	next      map[string]time.Time
	inflight  []Attempt
}

// Run polls until ctx ends or a newer leader fences this instance.
func (w *Worker) Run(ctx context.Context) error {
	defer w.Publisher.Close()
	w.loadPositions(ctx)
	for ctx.Err() == nil {
		started := time.Now()
		err := w.Publisher.RunFenced(ctx, w.cycle)
		if err == nil {
			w.advance()
		}
		w.report(err)
		if errors.Is(err, ErrFenced) {
			return err
		}
		if !sleep(ctx, w.delayAfter(started)) {
			break
		}
	}
	return ctx.Err()
}

// loadPositions reads where the previous leader stopped. Without a stored position
// the source is polled from the beginning, and unique keys drop what is already stored.
func (w *Worker) loadPositions(ctx context.Context) {
	w.next = map[string]time.Time{}
	for _, endpoint := range w.Endpoints {
		position, found, err := w.Positions.PollPosition(ctx, endpoint.Name)
		if err != nil {
			w.Logger.Warn("poll_position_unavailable", "endpoint", endpoint.Name)
		}
		if found {
			w.next[endpoint.Name] = position
		}
	}
}

func (w *Worker) cycle(ctx context.Context) ([]Attempt, error) {
	w.inflight = fetchAll(ctx, w.pending())
	return w.inflight, ctx.Err()
}

// advance moves positions forward only after the cycle committed, so an aborted
// transaction is fetched again instead of leaving a gap.
func (w *Worker) advance() {
	for _, attempt := range w.inflight {
		if attempt.Err == nil {
			w.next[attempt.Endpoint] = attempt.Position
		}
	}
	w.inflight = nil
}

// pending lists the fetches of this cycle, skipping endpoints whose breaker is open.
func (w *Worker) pending() []pendingFetch {
	var fetches []pendingFetch
	now := time.Now()
	for _, endpoint := range w.Endpoints {
		if !endpoint.Breaker.Allow(now) {
			continue
		}
		since := w.next[endpoint.Name]
		if !since.IsZero() {
			since = since.Add(-w.Overlap)
		}
		fetches = append(fetches, pendingFetch{endpoint: endpoint, since: since, correlationID: newCorrelationID()})
	}
	return fetches
}

func (w *Worker) report(err error) {
	outcome := "ok"
	switch {
	case errors.Is(err, ErrFenced):
		outcome = "fenced"
		w.Logger.Warn("poll_fenced", "source", w.Source)
	case err != nil:
		outcome = "failed"
		w.Logger.Warn("poll_cycle_failed", "source", w.Source, "reason", err.Error())
	}
	w.Observe(w.Source, outcome)
}

func (w *Worker) delayAfter(started time.Time) time.Duration {
	delay := max(w.Interval-time.Since(started), 0)
	return delay + time.Duration(rand.Int64N(max(1, int64(w.Interval/10))))
}

func newCorrelationID() string {
	id, err := hazard.UUID()
	if err != nil {
		return "poll-" + time.Now().UTC().Format("20060102T150405.000000000")
	}
	return id
}

func sleep(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
