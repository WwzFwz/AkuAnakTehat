package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"testing"
	"time"
)

// lazyPool never connects in these tests; it only identifies a copy.
func lazyPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), "postgres://test:test@127.0.0.1:1/test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func testShards(t *testing.T) (*ShardSet, *Shard) {
	shard := &Shard{Name: "shard-2", Primary: lazyPool(t), Replica: lazyPool(t)}
	return &ShardSet{Shards: []*Shard{shard}, ReadPolicy: ReadPolicy{UnitTimeout: 200 * time.Millisecond, UnreachableBackoff: time.Hour}}, shard
}

// silentPrimary waits out its deadline like a node that is gone, and counts its reads.
func silentPrimary(shard *Shard, primaryReads *int) func(context.Context, *pgxpool.Pool) error {
	return func(ctx context.Context, pool *pgxpool.Pool) error {
		if pool == shard.Primary {
			*primaryReads++
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
}

func TestSilentPrimaryIsSkippedAfterOneTimeout(t *testing.T) {
	set, shard := testShards(t)
	primaryReads := 0

	first := set.readShard(context.Background(), shard, silentPrimary(shard, &primaryReads))
	started := time.Now()
	second := set.readShard(context.Background(), shard, silentPrimary(shard, &primaryReads))

	if first != nil || second != nil || primaryReads != 1 {
		t.Fatalf("errors %v %v, primary reads %d; want the replica to answer and one primary read", first, second, primaryReads)
	}
	if elapsed := time.Since(started); elapsed > 50*time.Millisecond {
		t.Fatalf("second read took %v; a skipped primary must cost nothing", elapsed)
	}
}

func TestSkippedPrimaryIsProbedAgainAfterTheBackoff(t *testing.T) {
	set, shard := testShards(t)
	set.ReadPolicy.UnreachableBackoff = 10 * time.Millisecond
	primaryReads := 0

	_ = set.readShard(context.Background(), shard, silentPrimary(shard, &primaryReads))
	time.Sleep(20 * time.Millisecond)
	_ = set.readShard(context.Background(), shard, silentPrimary(shard, &primaryReads))

	if primaryReads != 2 {
		t.Fatalf("primary reads %d; want a probe after the backoff", primaryReads)
	}
}

func TestQueryErrorsDoNotSkipACopy(t *testing.T) {
	set, shard := testShards(t)
	failing := errors.New("syntax error")

	_ = set.readShard(context.Background(), shard, func(context.Context, *pgxpool.Pool) error { return failing })

	if set.unreachable.skipped(shard.Primary, time.Now()) || set.unreachable.skipped(shard.Replica, time.Now()) {
		t.Fatal("a query error marked a copy unreachable")
	}
}

func TestShardWithBothCopiesSkippedFailsAtOnce(t *testing.T) {
	set, shard := testShards(t)
	silent := func(ctx context.Context, _ *pgxpool.Pool) error { <-ctx.Done(); return ctx.Err() }
	_ = set.readShard(context.Background(), shard, silent)

	started := time.Now()
	err := set.readShard(context.Background(), shard, silent)

	if err == nil || time.Since(started) > 50*time.Millisecond {
		t.Fatalf("err %v after %v; want an immediate failure", err, time.Since(started))
	}
}
