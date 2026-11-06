package poller

import (
	"context"
	"sync"
	"time"
)

type pendingFetch struct {
	endpoint      *Endpoint
	since         time.Time
	correlationID string
}

// fetchAll calls every endpoint of one cycle at once and records breaker outcomes.
// It is the only place in this package that starts goroutines; each endpoint has
// its own breaker, so no two goroutines touch the same breaker.
func fetchAll(ctx context.Context, fetches []pendingFetch) []Attempt {
	attempts := make([]Attempt, len(fetches))
	var wg sync.WaitGroup
	for i, fetch := range fetches {
		wg.Add(1)
		go func() {
			defer wg.Done()
			attempts[i] = fetchOne(ctx, fetch)
		}()
	}
	wg.Wait()
	return attempts
}

func fetchOne(ctx context.Context, fetch pendingFetch) Attempt {
	attempt := Attempt{Endpoint: fetch.endpoint.Name, CorrelationID: fetch.correlationID, StartedAt: time.Now().UTC()}
	attempt.Response, attempt.Err = fetch.endpoint.Fetch(ctx, fetch.since, fetch.correlationID)
	if attempt.Err != nil {
		fetch.endpoint.Breaker.Failure(time.Now())
		return attempt
	}
	fetch.endpoint.Breaker.Success()
	attempt.Position = attempt.Response.ServerTime
	if attempt.Position.IsZero() {
		attempt.Position = attempt.StartedAt
	}
	return attempt
}
