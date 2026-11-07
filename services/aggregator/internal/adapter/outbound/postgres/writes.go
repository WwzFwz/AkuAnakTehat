package postgres

import (
	"context"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/canonicalize"
	"example.com/akuanaktehat/aggregator/internal/application/ingest"
	"fmt"
	"github.com/jackc/pgx/v5"
	"time"
)

const (
	sqlSavePosition = `INSERT INTO poll_positions (endpoint, position) VALUES ($1, $2)
ON CONFLICT (endpoint) DO UPDATE SET position = greatest(poll_positions.position, excluded.position)`

	sqlRecordEndpoint = `UPDATE source_endpoint_status SET healthy = $2, last_attempt_at = $3,
  last_success_at = CASE WHEN $4 THEN $3 ELSE last_success_at END,
  consecutive_failures = CASE WHEN $4 THEN 0 ELSE consecutive_failures + 1 END, last_error = NULLIF($5, '')
WHERE endpoint = $1 AND (last_attempt_at IS NULL OR last_attempt_at <= $3)`

	sqlRollUpSource = `UPDATE source_status SET status = s.state, last_attempt_at = $2,
  last_success_at = CASE WHEN s.state = 'HEALTHY' THEN s.success ELSE source_status.last_success_at END,
  stale_since = CASE WHEN s.state = 'HEALTHY' THEN NULL WHEN source_status.stale_since IS NULL THEN $2 ELSE source_status.stale_since END,
  consecutive_failures = s.failures, last_error = s.error
FROM (SELECT CASE WHEN bool_and(healthy) THEN 'HEALTHY'
    WHEN bool_or(healthy) OR bool_or(consecutive_failures = 0 AND last_success_at IS NOT NULL) THEN 'DEGRADED'
    ELSE 'DOWN' END state, min(last_success_at) success, sum(consecutive_failures)::int failures, max(last_error) error
  FROM source_endpoint_status WHERE source = $1) s
WHERE source_status.source = $1`

	// The casts are required: $3 is both a column value and a CASE result, and without
	// them PostgreSQL deduces timestamptz for one use and text for the other.
	sqlSourceStatus = `INSERT INTO source_status (source, status, last_attempt_at, last_success_at, stale_since, last_error)
VALUES ($1, $2::text, $3::timestamptz, CASE WHEN $2::text = 'HEALTHY' THEN $3::timestamptz END, $4::timestamptz, NULLIF($5::text, ''))
ON CONFLICT (source) DO UPDATE SET status = excluded.status, last_attempt_at = excluded.last_attempt_at,
  last_success_at = COALESCE(excluded.last_success_at, source_status.last_success_at),
  stale_since = excluded.stale_since, last_error = excluded.last_error
WHERE source_status.last_attempt_at IS NULL OR source_status.last_attempt_at <= excluded.last_attempt_at`

	sqlSaveReport = `INSERT INTO field_reports (report_id, client_id, received_at, correlation_id, payload, content_sha256)
VALUES ($1::uuid, $2, $3, $4, $5, $6) ON CONFLICT (report_id) DO NOTHING`

	sqlReportHash = `SELECT content_sha256 FROM field_reports WHERE report_id = $1::uuid`
)

// SaveUnprocessed stores row on the shard of its hazard when known, and falls back to
// any reachable shard: losing a failed message is worse than storing it elsewhere.
func (s *ShardSet) SaveUnprocessed(ctx context.Context, row ingest.Unprocessed) error {
	key := row.HazardID
	if key == "" {
		key = row.MessageID
	}
	var failures []error
	for _, shard := range s.preferredOrder(key) {
		err := s.withTx(ctx, shard.Primary, func(ctx context.Context, tx pgx.Tx) error { return insertUnprocessed(ctx, tx, row) })
		if err == nil {
			return nil
		}
		failures = append(failures, fmt.Errorf("%s: %w", shard.Name, err))
	}
	return fmt.Errorf("%w: %w", ingest.ErrNoUnit, errors.Join(failures...))
}

// SavePollPosition writes to every reachable shard; readers take the largest value.
func (s *ShardSet) SavePollPosition(ctx context.Context, endpoint string, position time.Time) error {
	return s.onEveryShard(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sqlSavePosition, endpoint, position)
		return err
	})
}

// RecordPoll keeps M1's per-endpoint health roll-up on every reachable shard.
func (s *ShardSet) RecordPoll(ctx context.Context, status ingest.PollStatus) error {
	source := canonicalize.Source(status.Endpoint)
	ok := status.Outcome != ingest.PollFailed
	healthy := status.Outcome == ingest.PollHealthy
	return s.onEveryShard(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, sqlRecordEndpoint, status.Endpoint, healthy, status.AttemptedAt, ok, status.Code); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, sqlRollUpSource, source, status.AttemptedAt)
		return err
	})
}

// RecordSourceStatus stores a status reported by an adapter on every reachable shard.
func (s *ShardSet) RecordSourceStatus(ctx context.Context, status ingest.SourceStatus) error {
	return s.onEveryShard(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sqlSourceStatus, status.Source, status.Status, status.ObservedAt, status.StaleSince, status.Reason)
		return err
	})
}

// SaveFieldReport inserts the report once; a second copy is a duplicate or, when its
// content differs, a conflict that keeps the first copy.
func (s *ShardSet) SaveFieldReport(ctx context.Context, report ingest.FieldReport) (ingest.FieldReportOutcome, error) {
	outcome := ingest.ReportStored
	err := s.withTx(ctx, s.ShardFor(report.ReportID).Primary, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, sqlSaveReport, report.ReportID, report.ClientID, report.ReceivedAt,
			report.CorrelationID, report.Payload, report.ContentSHA256)
		if err != nil || tag.RowsAffected() == 1 {
			return err
		}
		var existing string
		if err = tx.QueryRow(ctx, sqlReportHash, report.ReportID).Scan(&existing); err != nil {
			return err
		}
		outcome = ingest.ReportDuplicate
		if existing != report.ContentSHA256 {
			outcome = ingest.ReportConflict
		}
		return nil
	})
	return outcome, err
}

// onEveryShard writes to all shards in parallel, so a dead shard costs one timeout
// instead of one per shard, and succeeds when at least one shard accepted the write.
func (s *ShardSet) onEveryShard(ctx context.Context, write func(context.Context, pgx.Tx) error) error {
	errs := fanOut(ctx, s.Shards, func(ctx context.Context, shard *Shard) error {
		return s.withTx(ctx, shard.Primary, write)
	})
	var failures []error
	for i, err := range errs {
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", s.Shards[i].Name, err))
		}
	}
	if len(failures) == len(s.Shards) {
		return fmt.Errorf("%w: %w", ingest.ErrNoUnit, errors.Join(failures...))
	}
	return nil
}
