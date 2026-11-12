package consumer

import (
	"context"
	"log/slog"

	"github.com/twmb/franz-go/pkg/kgo"

	"example.com/akuanaktehat/dashboard-updater/internal/contract"
)

// Offsets is the position kept in the view SQLite, next to the data it describes.
type Offsets interface {
	NextOffsets(ctx context.Context, topic string) (map[int32]int64, error)
	SaveOffset(ctx context.Context, at contract.Position) error
}

// Parts are what the consumer is built from.
type Parts struct {
	Processor Processor
	Offsets   Offsets
	Logger    *slog.Logger
	// Recorder counts consumed records; nil leaves them uncounted.
	Recorder Recorder
}

// Recorder counts one consumed record with outcome "ok" or "error".
type Recorder interface {
	Consumed(topic, outcome string)
}

// startOffsets replaces the group's committed offsets with the ones stored in
// SQLite. A partition with no stored offset starts from the beginning: after the
// view file is lost, for example when the pod moves to another node, the view is
// rebuilt from Kafka instead of continuing with a hole.
func startOffsets(ctx context.Context, offsets Offsets, assigned map[string]map[int32]kgo.Offset) (map[string]map[int32]kgo.Offset, error) {
	start := make(map[string]map[int32]kgo.Offset, len(assigned))
	for topic, partitions := range assigned {
		stored, err := offsets.NextOffsets(ctx, topic)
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

// Skip stores the position of a record that was sent to the DLQ.
func (c *Consumer) Skip(ctx context.Context, at contract.Position) error {
	return c.Offsets.SaveOffset(ctx, at)
}

func positionOf(r *kgo.Record) contract.Position {
	return contract.Position{Topic: r.Topic, Partition: r.Partition, Offset: r.Offset}
}
