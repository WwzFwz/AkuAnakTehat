package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

// relayLockID is the advisory lock that makes one Aggregator instance the relay of a shard.
const relayLockID = 7021001

const (
	sqlTryRelayLock = `SELECT pg_try_advisory_lock($1)`
	sqlLockStillOwn = `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND objid = $1 AND pid = pg_backend_pid() AND granted`
)

// RelayLease holds the relay lock of one shard on a dedicated connection. The lock
// dies with the connection, so a crashed or frozen holder loses it once PostgreSQL
// drops its session, and short TCP keepalives make that happen within seconds.
type RelayLease struct {
	Shard   *Shard
	Timeout time.Duration
	conn    *pgxpool.Conn
}

// Leases returns one relay lease per shard, in shard order.
func (s *ShardSet) Leases() []*RelayLease {
	leases := make([]*RelayLease, len(s.Shards))
	for i, shard := range s.Shards {
		leases[i] = &RelayLease{Shard: shard, Timeout: s.Timeout}
	}
	return leases
}

// TryAcquire takes the lock when nobody holds it.
func (l *RelayLease) TryAcquire(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, l.Timeout)
	defer cancel()
	conn, err := l.Shard.Primary.Acquire(ctx)
	if err != nil {
		return false, err
	}
	var acquired bool
	if err = conn.QueryRow(ctx, sqlTryRelayLock, relayLockID).Scan(&acquired); err != nil || !acquired {
		conn.Release()
		return false, err
	}
	l.conn = conn
	return true, nil
}

// Check fails when the lock or its connection is gone. The relay must then stop
// before publishing anything else.
func (l *RelayLease) Check(ctx context.Context) error {
	if l.conn == nil {
		return errors.New("relay lease not held")
	}
	ctx, cancel := context.WithTimeout(ctx, l.Timeout)
	defer cancel()
	var held int
	if err := l.conn.QueryRow(ctx, sqlLockStillOwn, relayLockID).Scan(&held); err != nil {
		return err
	}
	if held != 1 {
		return errors.New("relay lease lost")
	}
	return nil
}

// Release gives the lock back by closing its connection.
func (l *RelayLease) Release() {
	if l.conn == nil {
		return
	}
	_ = l.conn.Conn().Close(context.Background())
	l.conn.Release()
	l.conn = nil
}

// Name is the shard this lease protects.
func (l *RelayLease) Name() string { return l.Shard.Name }
