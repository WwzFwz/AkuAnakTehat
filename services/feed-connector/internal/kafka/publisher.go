// Package kafka writes feed events to bnpb.satellite.raw.v1 in Kafka transactions.
// The topic itself is the connector's position: the next offset to read is one past
// the largest feed_offset header among committed records.
package kafka

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"example.com/akuanaktehat/feed-connector/internal/relay"
)

// Header names of docs/api/topics.md plus feed_offset for this topic.
const (
	headerMessageID     = "message_id"
	headerKind          = "kind"
	headerSource        = "source"
	headerReceivedAt    = "received_at"
	headerCorrelationID = "correlation_id"
	headerTraceParent   = "traceparent"
	headerContentType   = "content_type"
	headerFeedOffset    = "feed_offset"
	sourceSatelit       = "SATELIT"
	maxRecordBytes      = 16 << 20
)

// Options configures the transactional producer.
type Options struct {
	Brokers         []string
	Topic           string
	TransactionalID string
	StartOffset     int64
	TraceParent     func(ctx context.Context) string
}

// Publisher owns one transactional client. A second connector with the same
// transactional.id fences this one, so two writers can never interleave.
type Publisher struct {
	client  *kgo.Client
	options Options
}

// New creates the client; it does not contact Kafka yet.
func New(options Options) (*Publisher, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(options.Brokers...),
		kgo.TransactionalID(options.TransactionalID),
		kgo.TransactionTimeout(30*time.Second),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.ProducerBatchMaxBytes(maxRecordBytes),
		kgo.FetchMaxBytes(maxRecordBytes),
		kgo.FetchIsolationLevel(kgo.ReadCommitted()),
		kgo.DefaultProduceTopic(options.Topic),
		kgo.DialTimeout(5*time.Second),
	)
	if err != nil {
		return nil, fmt.Errorf("kafka client: %w", err)
	}
	return &Publisher{client: client, options: options}, nil
}

// Publish writes the batch as one transaction. Nothing of a failed batch becomes
// visible to read_committed readers, so the relay simply reads it again.
func (p *Publisher) Publish(ctx context.Context, events []relay.Event) error {
	if err := p.client.BeginTransaction(); err != nil {
		return err
	}
	records := make([]*kgo.Record, len(events))
	for i, event := range events {
		records[i] = p.record(ctx, event)
	}
	if err := p.client.ProduceSync(ctx, records...).FirstErr(); err != nil {
		return p.abort(err)
	}
	return p.client.EndTransaction(ctx, kgo.TryCommit)
}

func (p *Publisher) abort(cause error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := p.client.AbortBufferedRecords(ctx); err != nil {
		return errors.Join(cause, err)
	}
	return errors.Join(cause, p.client.EndTransaction(ctx, kgo.TryAbort))
}

func (p *Publisher) record(ctx context.Context, event relay.Event) *kgo.Record {
	offset := strconv.FormatInt(event.Offset, 10)
	headers := []kgo.RecordHeader{
		{Key: headerMessageID, Value: []byte("feed:" + offset)},
		{Key: headerKind, Value: []byte(event.Name)},
		{Key: headerSource, Value: []byte(sourceSatelit)},
		{Key: headerReceivedAt, Value: []byte(event.ReceivedAt.UTC().Format(time.RFC3339Nano))},
		{Key: headerCorrelationID, Value: []byte("feed-" + offset)},
		{Key: headerContentType, Value: []byte("application/json")},
		{Key: headerFeedOffset, Value: []byte(offset)},
	}
	if p.options.TraceParent != nil {
		if parent := p.options.TraceParent(ctx); parent != "" {
			headers = append(headers, kgo.RecordHeader{Key: headerTraceParent, Value: []byte(parent)})
		}
	}
	return &kgo.Record{Topic: p.options.Topic, Partition: 0, Value: event.Data, Headers: headers}
}

// Ping reports whether a broker answers, for /ready.
func (p *Publisher) Ping(ctx context.Context) error { return p.client.Ping(ctx) }

// Close aborts nothing on purpose: an open transaction times out on the broker.
func (p *Publisher) Close() { p.client.Close() }

// errNoCommitted means the scanned window held no committed feed record.
var errNoCommitted = errors.New("no committed feed record in window")

// NextOffset returns one past the largest committed feed_offset, or StartOffset for
// an empty topic. Only committed records count, so an aborted batch is read again.
func (p *Publisher) NextOffset(ctx context.Context) (int64, error) {
	end, err := p.stableEnd(ctx)
	if err != nil || end == 0 {
		return p.options.StartOffset, err
	}
	for window := int64(64); ; window *= 4 {
		start := max(0, end-window)
		last, err := p.lastFeedOffset(ctx, start, end)
		if err == nil {
			return last + 1, nil
		}
		if !errors.Is(err, errNoCommitted) || start == 0 {
			return p.options.StartOffset, ignoreEmpty(err)
		}
	}
}

func ignoreEmpty(err error) error {
	if errors.Is(err, errNoCommitted) {
		return nil
	}
	return err
}

// stableEnd is the last stable offset of partition 0: records below it are decided.
func (p *Publisher) stableEnd(ctx context.Context) (int64, error) {
	offsets, err := kadm.NewClient(p.client).ListCommittedOffsets(ctx, p.options.Topic)
	if err != nil {
		return 0, err
	}
	offset, ok := offsets.Lookup(p.options.Topic, 0)
	if !ok {
		return 0, fmt.Errorf("topic %s partition 0 not found", p.options.Topic)
	}
	return offset.Offset, offset.Err
}
