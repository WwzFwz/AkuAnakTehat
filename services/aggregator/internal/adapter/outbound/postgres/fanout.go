package postgres

import (
	"context"
	"sync"
)

// fanOut runs call on every shard at once and returns one result per shard, in
// shard order. It is the only place in this package that starts goroutines.
func fanOut[T any](ctx context.Context, shards []*Shard, call func(context.Context, *Shard) T) []T {
	results := make([]T, len(shards))
	var wg sync.WaitGroup
	for i, shard := range shards {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = call(ctx, shard)
		}()
	}
	wg.Wait()
	return results
}
