// Package source reads bnpb.satellite.raw.v1 directly by partition. The offset lives
// in SQLite with the fire state, so no consumer group is used.
package source

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"example.com/akuanaktehat/fire-processor/internal/fire"
	"example.com/akuanaktehat/fire-processor/internal/processor"
)

// Source wraps one read_committed client positioned at the stored offset.
type Source struct {
	client   *kgo.Client
	maxBatch int
}

// Options position the reader.
type Options struct {
	Brokers  []string
	Topic    string
	Offset   int64
	MaxBatch int
}

// New positions the reader at Offset of partition 0 of Topic.
func New(o Options) (*Source, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(o.Brokers...),
		kgo.FetchIsolationLevel(kgo.ReadCommitted()),
		kgo.FetchMaxBytes(16<<20),
		kgo.ConsumePartitions(map[string]map[int32]kgo.Offset{o.Topic: {0: kgo.NewOffset().At(o.Offset)}}),
		kgo.DialTimeout(5*time.Second),
	)
	if err != nil {
		return nil, err
	}
	return &Source{client: client, maxBatch: o.MaxBatch}, nil
}

// Fetch waits for records. Retriable broker errors are retried inside the client;
// anything returned here is fatal for this process.
func (s *Source) Fetch(ctx context.Context) (processor.Fetched, error) {
	fetches := s.client.PollRecords(ctx, s.maxBatch)
	if ctx.Err() != nil {
		return processor.Fetched{}, ctx.Err()
	}
	var fetchErr error
	fetches.EachError(func(_ string, _ int32, err error) { fetchErr = errors.Join(fetchErr, err) })
	if fetchErr != nil {
		return processor.Fetched{}, fetchErr
	}
	fetched := processor.Fetched{}
	fetches.EachPartition(func(partition kgo.FetchTopicPartition) {
		fetched.HighWatermark = max(fetched.HighWatermark, partition.HighWatermark)
		for _, record := range partition.Records {
			fetched.Records = append(fetched.Records, convert(record))
		}
	})
	return fetched, nil
}

func convert(record *kgo.Record) processor.Record {
	headers := map[string]string{}
	for _, h := range record.Headers {
		headers[h.Key] = string(h.Value)
	}
	feedOffset, err := strconv.ParseInt(headers["feed_offset"], 10, 64)
	if err != nil {
		feedOffset = -1
	}
	received, _ := time.Parse(time.RFC3339Nano, headers["received_at"])
	return processor.Record{KafkaOffset: record.Offset, FeedOffset: feedOffset, Kind: headers["kind"], Value: record.Value,
		Trigger: fire.Trigger{ReceivedAt: received, CorrelationID: headers["correlation_id"], TraceParent: headers["traceparent"]}}
}

// Ping reports whether a broker answers.
func (s *Source) Ping(ctx context.Context) error { return s.client.Ping(ctx) }

// Close releases the client.
func (s *Source) Close() { s.client.Close() }
