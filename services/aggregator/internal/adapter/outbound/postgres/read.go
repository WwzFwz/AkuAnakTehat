package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"net"
	"sync"
	"time"
)

// primaryShare is the part of the per-shard read budget given to the primary before
// the replica is tried. A dead node does not refuse connections, it just stays silent.
const primaryShare = 0.6

// defaultUnreachableBackoff is how long a copy that did not answer is skipped.
const defaultUnreachableBackoff = 2 * time.Second

// ReadPolicy bounds how long one request waits for one shard.
type ReadPolicy struct {
	UnitTimeout time.Duration
	// UnreachableBackoff is how long a copy that timed out or refused the connection
	// is skipped before one read probes it again. Zero means two seconds.
	UnreachableBackoff time.Duration
}

// errCopySkipped is the read result of a copy that is still inside its backoff.
var errCopySkipped = errors.New("shard copy recently unreachable")

// unreachableCopies remembers, per pool, until when a silent copy is skipped. Without
// it every request waits the full budget for a dead copy, and a partial answer
// arrives too late for the Client API deadline.
type unreachableCopies struct {
	mu    sync.Mutex
	until map[*pgxpool.Pool]time.Time
}

func (u *unreachableCopies) skipped(pool *pgxpool.Pool, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return now.Before(u.until[pool])
}

func (u *unreachableCopies) record(pool *pgxpool.Pool, err error, now time.Time, backoff time.Duration) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.until == nil {
		u.until = map[*pgxpool.Pool]time.Time{}
	}
	switch {
	case err == nil:
		delete(u.until, pool)
	case unreachable(err):
		u.until[pool] = now.Add(backoff)
	}
}

// unreachable is a failure that says the copy did not answer, not that the query was wrong.
func unreachable(err error) bool {
	var connectErr *pgconn.ConnectError
	var netErr net.Error
	return !isDefinitive(err) && (errors.Is(err, context.DeadlineExceeded) || errors.As(err, &connectErr) || errors.As(err, &netErr))
}

// readShard runs read against the shard primary, then against its replica when the
// primary fails. Replication is synchronous, so a committed row is on both copies.
// A copy that recently did not answer is skipped until its backoff ends.
func (s *ShardSet) readShard(ctx context.Context, shard *Shard, read func(context.Context, *pgxpool.Pool) error) error {
	budget := s.ReadPolicy.UnitTimeout
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	err := errCopySkipped
	if !s.unreachable.skipped(shard.Primary, time.Now()) {
		primaryCtx, cancelPrimary := context.WithTimeout(ctx, time.Duration(float64(budget)*primaryShare))
		err = read(primaryCtx, shard.Primary)
		cancelPrimary()
		s.noteRead(ctx, shard.Primary, err)
	}
	if err == nil || shard.Replica == nil || errors.Is(ctx.Err(), context.Canceled) || isDefinitive(err) {
		return err
	}
	if s.unreachable.skipped(shard.Replica, time.Now()) {
		return err
	}
	err = read(ctx, shard.Replica)
	s.noteRead(ctx, shard.Replica, err)
	return err
}

// noteRead records the outcome of one copy, unless the caller gave up first: a
// cancelled request says nothing about the copy.
func (s *ShardSet) noteRead(ctx context.Context, pool *pgxpool.Pool, err error) {
	if errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	backoff := s.ReadPolicy.UnreachableBackoff
	if backoff <= 0 {
		backoff = defaultUnreachableBackoff
	}
	s.unreachable.record(pool, err, time.Now(), backoff)
}

// definitiveError is a read result that the replica would only repeat.
type definitiveError struct{ err error }

func (d definitiveError) Error() string { return d.err.Error() }
func (d definitiveError) Unwrap() error { return d.err }

func isDefinitive(err error) bool {
	var d definitiveError
	return errors.As(err, &d)
}
