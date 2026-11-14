package unprocessed

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/application/ingest"
	"time"
)

// Report summarizes one operator reprocess call, per docs/api/ops.md.
type Report struct {
	Selected         int      `json:"selected"`
	Recovered        int      `json:"recovered"`
	StillUnprocessed int      `json:"still_unprocessed"`
	Remaining        int      `json:"remaining"`
	Partial          bool     `json:"partial"`
	UnavailableUnits []string `json:"unavailable_units"`
}

// Reprocess retries parked and retrying rows in received order, after the system
// was adapted. Rows are claimed first, so concurrent calls never take the same row.
func (s Service) Reprocess(ctx context.Context, source string, limit int) (Report, error) {
	if limit == 0 {
		limit = DefaultReprocess
	}
	if limit < 1 || limit > MaxLimit {
		return Report{}, ErrBadRequest
	}
	rows, unavailable := s.Store.ClaimForReprocess(ctx, source, limit, s.PassStart)
	report := Report{Selected: len(rows), UnavailableUnits: unavailable, Partial: len(unavailable) > 0}
	for _, row := range rows {
		if s.reprocessRow(ctx, row) {
			report.Recovered++
		} else {
			report.StillUnprocessed++
		}
	}
	// Every row tried in this call now has a newer last attempt, so the count is only
	// what later calls of this pass still have to take.
	remaining, err := s.Store.CountOpen(ctx, source, s.PassStart)
	if err != nil {
		report.Partial = true
	}
	report.Remaining = remaining
	return report, nil
}

// RetryDue applies retrying rows whose backoff expired. It is called by the retrier.
func (s Service) RetryDue(ctx context.Context) int {
	rows, _ := s.Store.ClaimDue(ctx, reprocessBatchSize)
	recovered := 0
	for _, row := range rows {
		if s.reprocessRow(ctx, row) {
			recovered++
		}
	}
	return recovered
}

// reprocessRow returns true when the row recovered. A transient failure schedules the
// next try with exponential backoff; a row that keeps failing ends up parked.
func (s Service) reprocessRow(ctx context.Context, row Row) bool {
	result, err := s.Reprocessor.Reprocess(ctx, row.Unprocessed)
	if err == nil && result.Resolves(row.MessageID) {
		return s.Store.MarkRecovered(ctx, row) == nil
	}
	if err == nil {
		// The ingest path does not rewrite every row it leaves unresolved, so the try
		// is recorded here; otherwise the pass picks the same rows again.
		_ = s.Store.Touch(ctx, row)
		return false
	}
	if row.Attempts+1 >= MaxAttempts {
		_ = s.Store.Park(ctx, row)
		return false
	}
	_ = s.Store.ScheduleRetry(ctx, row, time.Now().Add(Backoff(row.Attempts)))
	return false
}

// Backoff doubles from the first retry delay up to five minutes.
func Backoff(attempts int) time.Duration {
	delay := ingest.FirstRetryDelay
	for i := 1; i < attempts && delay < maxRetryDelay; i++ {
		delay *= 2
	}
	return min(delay, maxRetryDelay)
}
