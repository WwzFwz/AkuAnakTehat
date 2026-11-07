package kafka

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

// quietPoll ends a scan: with no writer running, a poll that returns nothing means
// every committed record below the stable end was already read. Aborted records and
// transaction markers are never returned, so they cannot keep the scan waiting.
const quietPoll = 2 * time.Second

// lastFeedOffset reads committed records in [start, end) of partition 0 with a
// short-lived reader and returns the largest feed_offset header seen.
func (p *Publisher) lastFeedOffset(ctx context.Context, start, end int64) (int64, error) {
	reader, err := kgo.NewClient(
		kgo.SeedBrokers(p.options.Brokers...),
		kgo.FetchIsolationLevel(kgo.ReadCommitted()),
		kgo.FetchMaxBytes(maxRecordBytes),
		kgo.ConsumePartitions(map[string]map[int32]kgo.Offset{p.options.Topic: {0: kgo.NewOffset().At(start)}}),
	)
	if err != nil {
		return 0, err
	}
	defer reader.Close()
	last := int64(-1)
	for {
		records, err := pollQuietly(ctx, reader)
		if err != nil || len(records) == 0 {
			return finish(last, err)
		}
		for _, record := range records {
			last = max(last, feedOffset(record))
			if record.Offset >= end-1 {
				return finish(last, nil)
			}
		}
	}
}

func pollQuietly(ctx context.Context, reader *kgo.Client) ([]*kgo.Record, error) {
	pollCtx, cancel := context.WithTimeout(ctx, quietPoll)
	defer cancel()
	fetches := reader.PollFetches(pollCtx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := fetches.Err(); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return nil, err
	}
	return fetches.Records(), nil
}

// finish turns "nothing found" into errNoCommitted so the caller widens the window.
func finish(last int64, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	if last < 0 {
		return 0, errNoCommitted
	}
	return last, nil
}

func feedOffset(record *kgo.Record) int64 {
	for _, header := range record.Headers {
		if header.Key == headerFeedOffset {
			if offset, err := strconv.ParseInt(string(header.Value), 10, 64); err == nil {
				return offset
			}
		}
	}
	return -1
}
