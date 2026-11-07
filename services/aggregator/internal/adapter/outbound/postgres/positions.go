package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

const sqlPollPosition = `SELECT position FROM poll_positions WHERE endpoint = $1`

// PollPosition returns the largest stored position of endpoint over the reachable
// shards. Positions are written to every shard only after their data was stored,
// so the largest one never runs ahead of data.
func (s *ShardSet) PollPosition(ctx context.Context, endpoint string) (time.Time, bool, error) {
	results := fanOut(ctx, s.Shards, func(ctx context.Context, shard *Shard) positionResult {
		var result positionResult
		result.err = s.readShard(ctx, shard, func(ctx context.Context, pool *pgxpool.Pool) error {
			err := pool.QueryRow(ctx, sqlPollPosition, endpoint).Scan(&result.at)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		})
		return result
	})
	var latest time.Time
	var failures []error
	for _, result := range results {
		if result.err != nil {
			failures = append(failures, result.err)
		} else if result.at.After(latest) {
			latest = result.at
		}
	}
	return latest.UTC(), !latest.IsZero(), errors.Join(failures...)
}

type positionResult struct {
	at  time.Time
	err error
}
