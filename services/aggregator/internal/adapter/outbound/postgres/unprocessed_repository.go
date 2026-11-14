package postgres

import (
	"context"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/unprocessed"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"sort"
	"strings"
	"time"
)

// claimLease keeps a claimed row away from other instances while it is reprocessed.
const claimLease = time.Minute

const (
	unprocessedColumns = `message_id, kind, source, endpoint, correlation_id, COALESCE(hazard_id::text, ''),
  COALESCE(source_ref_id, ''), received_at, reason, status, retryable, payload, payload_size, payload_sha256,
  payload_truncated, applied_stream, applied_offset, attempts, last_attempt_at`

	sqlFindUnprocessed = `SELECT ` + unprocessedColumns + ` FROM unprocessed WHERE message_id = $1`

	// Rows not tried since the pass began come first, so a batch never picks the same
	// unrecoverable rows again while untried ones wait behind them.
	sqlClaimOpen = `UPDATE unprocessed SET claimed_until = now() + $3::interval WHERE message_id IN (
  SELECT message_id FROM unprocessed WHERE status IN ('retrying','parked') AND ($1 = '' OR source = $1)
    AND (claimed_until IS NULL OR claimed_until < now())
  ORDER BY COALESCE(last_attempt_at, '-infinity') >= $4::timestamptz, received_at, message_id
  LIMIT $2 FOR UPDATE SKIP LOCKED)
RETURNING ` + unprocessedColumns

	sqlClaimDue = `UPDATE unprocessed SET claimed_until = now() + $2::interval WHERE message_id IN (
  SELECT message_id FROM unprocessed WHERE status = 'retrying' AND next_attempt_at <= now()
    AND (claimed_until IS NULL OR claimed_until < now())
  ORDER BY received_at, message_id LIMIT $1 FOR UPDATE SKIP LOCKED)
RETURNING ` + unprocessedColumns

	sqlScheduleRetry = `UPDATE unprocessed SET status = 'retrying', attempts = attempts + 1, last_attempt_at = now(),
  next_attempt_at = $2, claimed_until = NULL WHERE message_id = $1 AND status <> 'recovered'`

	sqlPark = `UPDATE unprocessed SET status = 'parked', retryable = false, attempts = attempts + 1,
  last_attempt_at = now(), next_attempt_at = NULL, claimed_until = NULL WHERE message_id = $1 AND status <> 'recovered'`

	sqlTouch = `UPDATE unprocessed SET last_attempt_at = now(), claimed_until = NULL
  WHERE message_id = $1 AND status <> 'recovered'`

	sqlRelease = `UPDATE unprocessed SET claimed_until = NULL WHERE message_id = ANY($1::text[])`

	sqlCountOpen = `SELECT count(*) FROM unprocessed WHERE status IN ('retrying','parked') AND ($1 = '' OR source = $1)
  AND COALESCE(last_attempt_at, '-infinity') < $2::timestamptz`

	sqlOpenByStatus = `SELECT source, status, count(*) FROM unprocessed WHERE status IN ('retrying','parked') GROUP BY 1, 2`
)

// UnprocessedStore implements the unprocessed port on the shard set. It is a
// separate type because the query port uses the same method names.
type UnprocessedStore struct{ *ShardSet }

// ListPerUnit reads open rows on every shard with the same filter and cursor.
func (s *UnprocessedStore) ListPerUnit(ctx context.Context, filter unprocessed.Filter) []unprocessed.UnitRows {
	statement, args := unprocessedStatement(filter)
	return fanOut(ctx, s.Shards, func(ctx context.Context, shard *Shard) unprocessed.UnitRows {
		unit := unprocessed.UnitRows{Unit: shard.Name}
		unit.Err = s.readShard(ctx, shard, func(ctx context.Context, pool *pgxpool.Pool) error {
			var err error
			unit.Rows, err = queryRows(ctx, pool, statement, args)
			return err
		})
		return unit
	})
}

func unprocessedStatement(filter unprocessed.Filter) (string, []any) {
	var sql strings.Builder
	var args []any
	arg := func(value any) string {
		args = append(args, value)
		return fmt.Sprintf("$%d", len(args))
	}
	sql.WriteString(`SELECT ` + unprocessedColumns + ` FROM unprocessed WHERE status IN ('retrying','parked')`)
	if filter.Source != "" {
		sql.WriteString(" AND source = " + arg(filter.Source))
	}
	if filter.Status != "" {
		sql.WriteString(" AND status = " + arg(filter.Status))
	}
	if filter.After != nil {
		sql.WriteString(" AND (received_at, message_id) > (" + arg(filter.After.ReceivedAt) + ", " + arg(filter.After.MessageID) + ")")
	}
	sql.WriteString(" ORDER BY received_at, message_id LIMIT " + arg(filter.Limit+1))
	return sql.String(), args
}

// Find looks for a row on every shard, because a row may live outside its home shard.
func (s *UnprocessedStore) Find(ctx context.Context, messageID string) (unprocessed.Row, error) {
	found := fanOut(ctx, s.Shards, func(ctx context.Context, shard *Shard) []unprocessed.Row {
		var rows []unprocessed.Row
		_ = s.readShard(ctx, shard, func(ctx context.Context, pool *pgxpool.Pool) error {
			var err error
			rows, err = queryRows(ctx, pool, sqlFindUnprocessed, []any{messageID})
			return err
		})
		return rows
	})
	for _, rows := range found {
		if len(rows) > 0 {
			return rows[0], nil
		}
	}
	return unprocessed.Row{}, unprocessed.ErrNotFound
}

// ClaimForReprocess claims up to limit open rows across shards: rows not tried since
// passStart first, each group oldest first.
func (s *UnprocessedStore) ClaimForReprocess(ctx context.Context, source string, limit int, passStart time.Time) ([]unprocessed.Row, []string) {
	return s.claim(ctx, limit, passStart, func(ctx context.Context, pool *pgxpool.Pool) ([]unprocessed.Row, error) {
		return queryRows(ctx, pool, sqlClaimOpen, []any{source, limit, claimLease.String(), passStart})
	})
}

// ClaimDue claims retrying rows whose backoff has expired.
func (s *UnprocessedStore) ClaimDue(ctx context.Context, limit int) ([]unprocessed.Row, []string) {
	return s.claim(ctx, limit, time.Time{}, func(ctx context.Context, pool *pgxpool.Pool) ([]unprocessed.Row, error) {
		return queryRows(ctx, pool, sqlClaimDue, []any{limit, claimLease.String()})
	})
}

// claim runs one claim on every shard primary and keeps the first limit rows. With a
// passStart, rows tried since then sort after the untried ones, matching the order of
// sqlClaimOpen. Rows claimed beyond limit are released at once: a lease kept on them
// hid most untried rows from the next calls for a whole minute.
func (s *UnprocessedStore) claim(ctx context.Context, limit int, passStart time.Time, run func(context.Context, *pgxpool.Pool) ([]unprocessed.Row, error)) ([]unprocessed.Row, []string) {
	perShard := fanOut(ctx, s.Shards, func(ctx context.Context, shard *Shard) claimed {
		ctx, cancel := context.WithTimeout(ctx, s.Timeout)
		defer cancel()
		rows, err := run(ctx, shard.Primary)
		return claimed{unit: shard.Name, rows: rows, err: err}
	})
	var rows []unprocessed.Row
	unavailable := []string{}
	for _, result := range perShard {
		if result.err != nil {
			unavailable = append(unavailable, result.unit)
			continue
		}
		rows = append(rows, result.rows...)
	}
	tried := func(row unprocessed.Row) bool { return !passStart.IsZero() && !row.LastAttemptAt.Before(passStart) }
	sort.SliceStable(rows, func(i, j int) bool {
		if tried(rows[i]) != tried(rows[j]) {
			return !tried(rows[i])
		}
		return rows[i].ReceivedAt.Before(rows[j].ReceivedAt)
	})
	if len(rows) > limit {
		s.release(ctx, rows[limit:])
		rows = rows[:limit]
	}
	return rows, unavailable
}

// release drops the lease of claimed rows that this call will not process. A failed
// release only leaves the lease to expire, as before.
func (s *UnprocessedStore) release(ctx context.Context, rows []unprocessed.Row) {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.MessageID)
	}
	_ = s.updateEverywhere(ctx, sqlRelease, ids)
}

type claimed struct {
	unit string
	rows []unprocessed.Row
	err  error
}

// MarkRecovered closes the row wherever it lives.
func (s *UnprocessedStore) MarkRecovered(ctx context.Context, row unprocessed.Row) error {
	return s.updateEverywhere(ctx, sqlMarkRecovered, row.MessageID)
}

// ScheduleRetry sets the next attempt of a retrying row.
func (s *UnprocessedStore) ScheduleRetry(ctx context.Context, row unprocessed.Row, next time.Time) error {
	return s.updateEverywhere(ctx, sqlScheduleRetry, row.MessageID, next)
}

// Park stops automatic retries of a row that kept failing.
func (s *UnprocessedStore) Park(ctx context.Context, row unprocessed.Row) error {
	return s.updateEverywhere(ctx, sqlPark, row.MessageID)
}

// Touch records a try that left the row unchanged and releases its claim.
func (s *UnprocessedStore) Touch(ctx context.Context, row unprocessed.Row) error {
	return s.updateEverywhere(ctx, sqlTouch, row.MessageID)
}

func (s *UnprocessedStore) updateEverywhere(ctx context.Context, statement string, args ...any) error {
	return s.onEveryShard(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, statement, args...)
		return err
	})
}

// CountOpen counts open rows not tried since passStart on the reachable shards.
func (s *UnprocessedStore) CountOpen(ctx context.Context, source string, passStart time.Time) (int, error) {
	counts := fanOut(ctx, s.Shards, func(ctx context.Context, shard *Shard) countResult {
		var n int
		err := s.readShard(ctx, shard, func(ctx context.Context, pool *pgxpool.Pool) error {
			return pool.QueryRow(ctx, sqlCountOpen, source, passStart).Scan(&n)
		})
		return countResult{n: n, err: err}
	})
	total := 0
	var failures []error
	for _, count := range counts {
		total += count.n
		if count.err != nil {
			failures = append(failures, count.err)
		}
	}
	return total, errors.Join(failures...)
}

type countResult struct {
	n   int
	err error
}

// OpenByStatus counts open rows per source and status, for the unprocessed gauge.
func (s *UnprocessedStore) OpenByStatus(ctx context.Context) (map[[2]string]int, error) {
	totals := map[[2]string]int{}
	for _, shard := range s.Shards {
		err := s.readShard(ctx, shard, func(ctx context.Context, pool *pgxpool.Pool) error {
			rows, err := pool.Query(ctx, sqlOpenByStatus)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var source, status string
				var n int
				if err = rows.Scan(&source, &status, &n); err != nil {
					return err
				}
				totals[[2]string{source, status}] += n
			}
			return rows.Err()
		})
		if err != nil {
			return totals, err
		}
	}
	return totals, nil
}

func queryRows(ctx context.Context, pool *pgxpool.Pool, statement string, args []any) ([]unprocessed.Row, error) {
	rows, err := pool.Query(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanRow)
}

func scanRow(row pgx.CollectableRow) (unprocessed.Row, error) {
	var r unprocessed.Row
	u := &r.Unprocessed
	var lastAttempt pgtype.Timestamptz
	err := row.Scan(&u.MessageID, &u.Kind, &u.Source, &u.Endpoint, &u.CorrelationID, &u.HazardID, &u.RefID,
		&u.ReceivedAt, &u.Reason, &u.Status, &u.Retryable, &u.Payload, &u.Truncation.Size, &u.Truncation.SHA256,
		&u.Truncation.Truncated, &u.Position.Stream, &u.Position.Offset, &r.Attempts, &lastAttempt)
	u.ReceivedAt, r.LastAttemptAt = u.ReceivedAt.UTC(), lastAttempt.Time.UTC()
	return r, err
}
