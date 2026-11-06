package poller

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

type fakePublisher struct {
	cycles  int
	fenceAt int
	got     [][]Attempt
	closed  bool
}

func (p *fakePublisher) RunFenced(ctx context.Context, cycle Cycle) error {
	p.cycles++
	if p.cycles == p.fenceAt {
		return ErrFenced
	}
	attempts, err := cycle(ctx)
	p.got = append(p.got, attempts)
	return err
}

func (p *fakePublisher) Close() { p.closed = true }

type fixedPositions map[string]time.Time

func (f fixedPositions) PollPosition(_ context.Context, endpoint string) (time.Time, bool, error) {
	stamp, ok := f[endpoint]
	return stamp, ok, nil
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestWorkerStopsWhenFencedAndNeverFetchesAgain(t *testing.T) {
	fetches := 0
	endpoint := &Endpoint{Name: "e", Breaker: Breaker{Threshold: 3, Cooldown: time.Second}, Fetch: func(context.Context, time.Time, string) (Response, error) {
		fetches++
		return Response{Body: []byte("[]")}, nil
	}}
	publisher := &fakePublisher{fenceAt: 3}
	worker := &Worker{Source: "BMKG", Endpoints: []*Endpoint{endpoint}, Publisher: publisher, Positions: fixedPositions{},
		Interval: time.Millisecond, Logger: quietLogger(), Observe: func(string, string) {}}

	err := worker.Run(context.Background())

	if !errors.Is(err, ErrFenced) || fetches != 2 || !publisher.closed {
		t.Fatalf("err %v fetches %d closed %v", err, fetches, publisher.closed)
	}
}

func TestWorkerStartsFromStoredPositionMinusOverlap(t *testing.T) {
	stored := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	var since time.Time
	endpoint := &Endpoint{Name: "e", Breaker: Breaker{Threshold: 3}, Fetch: func(_ context.Context, s time.Time, _ string) (Response, error) {
		since = s
		return Response{ServerTime: stored.Add(time.Minute)}, nil
	}}
	worker := &Worker{Source: "BMKG", Endpoints: []*Endpoint{endpoint}, Publisher: &fakePublisher{fenceAt: 2},
		Positions: fixedPositions{"e": stored}, Interval: time.Millisecond, Overlap: 2 * time.Minute, Logger: quietLogger(), Observe: func(string, string) {}}

	_ = worker.Run(context.Background())

	if !since.Equal(stored.Add(-2 * time.Minute)) {
		t.Fatalf("since %v", since)
	}
	if !worker.next["e"].Equal(stored.Add(time.Minute)) {
		t.Fatalf("next position %v", worker.next["e"])
	}
}

func TestOpenBreakerSkipsEndpoint(t *testing.T) {
	calls := 0
	failing := &Endpoint{Name: "e", Breaker: Breaker{Threshold: 1, Cooldown: time.Hour}, Fetch: func(context.Context, time.Time, string) (Response, error) {
		calls++
		return Response{}, errors.New("source_timeout")
	}}
	publisher := &fakePublisher{fenceAt: 4}
	worker := &Worker{Source: "PVMBG", Endpoints: []*Endpoint{failing}, Publisher: publisher, Positions: fixedPositions{},
		Interval: time.Millisecond, Logger: quietLogger(), Observe: func(string, string) {}}

	_ = worker.Run(context.Background())

	if calls != 1 || len(publisher.got[1]) != 0 {
		t.Fatalf("calls %d second cycle %v", calls, publisher.got[1])
	}
}

func TestPositionStaysWhenCycleDoesNotCommit(t *testing.T) {
	start := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	endpoint := &Endpoint{Name: "e", Breaker: Breaker{Threshold: 3}, Fetch: func(context.Context, time.Time, string) (Response, error) {
		return Response{ServerTime: start.Add(time.Hour)}, nil
	}}
	worker := &Worker{Source: "BMKG", Endpoints: []*Endpoint{endpoint}, Publisher: &abortingPublisher{},
		Positions: fixedPositions{"e": start}, Interval: time.Millisecond, Logger: quietLogger(), Observe: func(string, string) {}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	_ = worker.Run(ctx)

	if !worker.next["e"].Equal(start) {
		t.Fatalf("position moved to %v without a commit", worker.next["e"])
	}
}

type abortingPublisher struct{}

func (abortingPublisher) RunFenced(ctx context.Context, cycle Cycle) error {
	_, _ = cycle(ctx)
	return errors.New("broker unavailable")
}

func (abortingPublisher) Close() {}
