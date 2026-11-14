package unprocessed

import (
	"context"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/ingest"
	"time"
)

const (
	DefaultLimit       = 100
	MaxLimit           = 1000
	DefaultReprocess   = 500
	MaxAttempts        = 20
	maxRetryDelay      = 5 * time.Minute
	reprocessBatchSize = 100
)

var (
	ErrBadRequest  = errors.New("bad_request")
	ErrNotFound    = errors.New("not_found")
	ErrUnavailable = errors.New("unavailable")
)

// Filter selects open rows. Status is empty for both retrying and parked.
type Filter struct {
	Source string
	Status string
	Limit  int
	After  *Cursor
}

// Cursor is the last (received_at, message_id) already returned.
type Cursor struct {
	ReceivedAt time.Time `json:"r"`
	MessageID  string    `json:"m"`
}

// Row is a stored unprocessed message with its bookkeeping.
type Row struct {
	ingest.Unprocessed
	Attempts      int
	LastAttemptAt time.Time
}

// UnitRows is one unit's answer, or Err.
type UnitRows struct {
	Unit string
	Rows []Row
	Err  error
}

// Store reads and claims unprocessed rows on every unit.
type Store interface {
	ListPerUnit(ctx context.Context, filter Filter) []UnitRows
	Find(ctx context.Context, messageID string) (Row, error)
	ClaimForReprocess(ctx context.Context, source string, limit int, passStart time.Time) ([]Row, []string)
	ClaimDue(ctx context.Context, limit int) ([]Row, []string)
	MarkRecovered(ctx context.Context, row Row) error
	ScheduleRetry(ctx context.Context, row Row, next time.Time) error
	Park(ctx context.Context, row Row) error
	// Touch records a try that left the row as it was and releases its claim.
	Touch(ctx context.Context, row Row) error
	CountOpen(ctx context.Context, source string, passStart time.Time) (int, error)
}

// Reprocessor applies one row again through the ingest path.
type Reprocessor interface {
	Reprocess(ctx context.Context, row ingest.Unprocessed) (ingest.Result, error)
}

type Service struct {
	Store       Store
	Reprocessor Reprocessor
	// PassStart begins the operator reprocess pass. Adapting the system means a
	// rollout, so it is the start of this instance: rows tried after it already met
	// the current rules, and only rows tried before it count as remaining.
	PassStart time.Time
}
