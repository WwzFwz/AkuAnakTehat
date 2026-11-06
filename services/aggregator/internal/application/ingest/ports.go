package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"example.com/akuanaktehat/aggregator/internal/domain/tsunami"
	"time"
)

// ErrNoUnit means no storage unit accepted the write. The caller retries later.
var ErrNoUnit = errors.New("no storage unit available")

// Store opens transactions on the storage unit that owns a hazard. It never
// exposes how units are chosen, so this package does not know about shards.
type Store interface {
	WithHazardTx(ctx context.Context, hazardID string, fn func(Tx) error) error
	GroupByUnit(hazardIDs []string) [][]int
	SaveUnprocessed(ctx context.Context, message Unprocessed) error
	SavePollPosition(ctx context.Context, endpoint string, position time.Time) error
	RecordPoll(ctx context.Context, status PollStatus) error
	RecordSourceStatus(ctx context.Context, status SourceStatus) error
	SaveFieldReport(ctx context.Context, report FieldReport) (FieldReportOutcome, error)
}

// Tx is one transaction on one storage unit.
type Tx interface {
	Now(ctx context.Context) (time.Time, error)
	FindHazard(ctx context.Context, hazardID string) (StoredHazard, bool, error)
	PutHazard(ctx context.Context, stored StoredHazard) error
	FindWarning(ctx context.Context, warningID string) (StoredWarning, bool, error)
	PutWarning(ctx context.Context, stored StoredWarning) error
	WarningsFor(ctx context.Context, relatedEventID string) ([]tsunami.Warning, error)
	AppendOutbox(ctx context.Context, event OutboxEvent) error
	HeldBy(ctx context.Context, hazardID string) (string, bool, error)
	Hold(ctx context.Context, hazardID, messageID string) error
	Release(ctx context.Context, hazardID, resolvedID string) error
	SaveUnprocessed(ctx context.Context, message Unprocessed) error
	OpenRowFor(ctx context.Context, hazardID, payloadSHA256 string) (string, bool, error)
}

// StoredHazard is a hazard row plus the stream position of the message that last changed it.
type StoredHazard struct {
	Record  hazard.Record
	Applied Position
}

// StoredWarning is a tsunami warning plus the stream position that last changed it.
type StoredWarning struct {
	Warning tsunami.Warning
	Applied Position
}

type OutboxEvent struct {
	EventID, HazardID string
	Version           int64
	Payload           json.RawMessage
	CreatedAt         time.Time
}

// PollStatus is the outcome of one fetch of one source endpoint.
type PollStatus struct {
	Endpoint    string
	Outcome     PollOutcome
	Code        string
	AttemptedAt time.Time
}

type PollOutcome string

const (
	PollHealthy  PollOutcome = "healthy"
	PollDegraded PollOutcome = "degraded"
	PollFailed   PollOutcome = "failed"
)

// SourceStatus is reported by adapters for sources the Aggregator does not poll.
type SourceStatus struct {
	Source     string     `json:"source"`
	Status     string     `json:"status"`
	ObservedAt time.Time  `json:"observed_at"`
	StaleSince *time.Time `json:"stale_since,omitempty"`
	Reason     string     `json:"reason"`
}
