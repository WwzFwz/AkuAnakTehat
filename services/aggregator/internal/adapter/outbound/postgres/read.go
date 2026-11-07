package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

// primaryShare is the part of the per-shard read budget given to the primary before
// the replica is tried. A dead node does not refuse connections, it just stays silent.
const primaryShare = 0.6

// ReadPolicy bounds how long one request waits for one shard.
type ReadPolicy struct {
	UnitTimeout time.Duration
}

// readShard runs read against the shard primary, then against its replica when the
// primary fails. Replication is synchronous, so a committed row is on both copies.
func (s *ShardSet) readShard(ctx context.Context, shard *Shard, read func(context.Context, *pgxpool.Pool) error) error {
	budget := s.ReadPolicy.UnitTimeout
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	primaryCtx, cancelPrimary := context.WithTimeout(ctx, time.Duration(float64(budget)*primaryShare))
	err := read(primaryCtx, shard.Primary)
	cancelPrimary()
	if err == nil || shard.Replica == nil || errors.Is(ctx.Err(), context.Canceled) || isDefinitive(err) {
		return err
	}
	return read(ctx, shard.Replica)
}

// definitiveError is a read result that the replica would only repeat.
type definitiveError struct{ err error }

func (d definitiveError) Error() string { return d.err.Error() }
func (d definitiveError) Unwrap() error { return d.err }

func isDefinitive(err error) bool {
	var d definitiveError
	return errors.As(err, &d)
}
