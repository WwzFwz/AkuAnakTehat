// Package offsets starts each assigned partition from the offset kept in SQLite.
package offsets

import (
	"context"

	"github.com/twmb/franz-go/pkg/kgo"

	"example.com/akuanaktehat/notifier/internal/contract"
)

// Store is the position kept in SQLite, next to the data it describes.
type Store interface {
	NextOffsets(ctx context.Context, topic string) (map[int32]int64, error)
	SaveOffset(ctx context.Context, at contract.Position) error
}

// Adjust replaces the group's committed offsets with the ones in store. A partition
// with no stored offset starts from the beginning: after the SQLite file is lost,
// for example when the pod moves to another node, the state is rebuilt from Kafka
// instead of continuing with a hole.
func Adjust(store Store) kgo.GroupOpt {
	return kgo.AdjustFetchOffsetsFn(func(ctx context.Context, assigned map[string]map[int32]kgo.Offset) (map[string]map[int32]kgo.Offset, error) {
		return Start(ctx, store, assigned)
	})
}

// Start returns the offset each assigned partition resumes from.
func Start(ctx context.Context, store Store, assigned map[string]map[int32]kgo.Offset) (map[string]map[int32]kgo.Offset, error) {
	start := make(map[string]map[int32]kgo.Offset, len(assigned))
	for topic, partitions := range assigned {
		stored, err := store.NextOffsets(ctx, topic)
		if err != nil {
			return nil, err
		}
		start[topic] = make(map[int32]kgo.Offset, len(partitions))
		for partition := range partitions {
			start[topic][partition] = kgo.NewOffset().AtStart()
			if next, ok := stored[partition]; ok {
				start[topic][partition] = kgo.NewOffset().At(next)
			}
		}
	}
	return start, nil
}

// Of returns the position of a record.
func Of(r *kgo.Record) contract.Position {
	return contract.Position{Topic: r.Topic, Partition: r.Partition, Offset: r.Offset}
}
