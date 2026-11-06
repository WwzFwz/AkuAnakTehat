package ingest

import (
	"context"
	app "example.com/akuanaktehat/aggregator/internal/application/ingest"
	"math/rand/v2"
	"time"
)

const (
	firstBackoff = 100 * time.Millisecond
	maxBackoff   = 5 * time.Second
)

// retry calls attempt until it succeeds, ctx ends, or budget is spent. A zero budget
// retries until ctx ends.
func retry(ctx context.Context, budget time.Duration, attempt func() (app.Result, error)) (app.Result, error) {
	deadline := time.Now().Add(budget)
	backoff := firstBackoff
	for {
		result, err := attempt()
		if err == nil || ctx.Err() != nil || (budget > 0 && time.Now().After(deadline)) {
			return result, err
		}
		if !pause(ctx, jitter(backoff)) {
			return result, err
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func jitter(delay time.Duration) time.Duration {
	return delay/2 + time.Duration(rand.Int64N(int64(delay/2)+1))
}

func pause(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
