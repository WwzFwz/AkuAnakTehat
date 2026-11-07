package postgres

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/application/ingest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

// transaction implements ingest.Tx on one shard primary. Every statement is bounded
// by the transaction deadline, whatever context the caller passes.
type transaction struct {
	tx       pgx.Tx
	deadline time.Time
	now      time.Time
}

func (t *transaction) bounded(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithDeadline(ctx, t.deadline)
}

// WithHazardTx runs fn in one transaction on the shard that owns hazardID.
func (s *ShardSet) WithHazardTx(ctx context.Context, hazardID string, fn func(ingest.Tx) error) error {
	return s.withTx(ctx, s.ShardFor(hazardID).Primary, func(txCtx context.Context, tx pgx.Tx) error {
		deadline, _ := txCtx.Deadline()
		return fn(&transaction{tx: tx, deadline: deadline})
	})
}

// withTx keeps begin, commit, and rollback in one place. Rollback uses a fresh
// context so a cancelled caller still releases the connection cleanly.
func (s *ShardSet) withTx(ctx context.Context, pool *pgxpool.Pool, fn func(context.Context, pgx.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancelCleanup := context.WithTimeout(context.Background(), time.Second)
		defer cancelCleanup()
		_ = tx.Rollback(cleanup)
	}()
	if err = fn(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Now returns the shard clock once per transaction, so ingested_at follows the storage owner.
func (t *transaction) Now(ctx context.Context) (time.Time, error) {
	if !t.now.IsZero() {
		return t.now, nil
	}
	ctx, cancel := t.bounded(ctx)
	defer cancel()
	if err := t.tx.QueryRow(ctx, sqlNow).Scan(&t.now); err != nil {
		return time.Time{}, err
	}
	t.now = t.now.UTC().Truncate(time.Microsecond)
	return t.now, nil
}

const sqlNow = `SELECT now()`
