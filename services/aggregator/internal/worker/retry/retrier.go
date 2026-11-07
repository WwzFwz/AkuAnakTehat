package retry

import (
	"context"
	"log/slog"
	"time"
)

// DueRetrier applies retrying rows whose backoff expired and reports how many recovered.
type DueRetrier interface {
	RetryDue(ctx context.Context) int
}

// Worker runs the retrier on a fixed interval. Rows are claimed with SKIP LOCKED,
// so every instance can run it at once without taking the same row twice.
type Worker struct {
	Retrier  DueRetrier
	Interval time.Duration
	Logger   *slog.Logger
}

func (w *Worker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if recovered := w.Retrier.RetryDue(ctx); recovered > 0 {
				w.Logger.Info("unprocessed_recovered", "count", recovered)
			}
		}
	}
}
