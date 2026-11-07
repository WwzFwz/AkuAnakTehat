// Package publish sends outbox rows to bnpb.ingest.raw.v1 as canonical_hazard
// messages. It owns the only goroutine that talks to Kafka as a producer.
package publish

import (
	"context"
	"log/slog"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"example.com/akuanaktehat/fire-processor/internal/store"
)

// Outbox is the store side of the relay.
type Outbox interface {
	PendingOutbox(ctx context.Context, limit int) ([]store.Pending, error)
	MarkSent(ctx context.Context, seq int64) error
}

// Recorder counts produced records.
type Recorder interface {
	Produced(count int, err error, started time.Time)
}

// Relay delivers rows in outbox order. A row is deleted only after Kafka acknowledged
// it; a crash in between sends it again with the same message_id, and the Aggregator
// recognises the unchanged content.
type Relay struct {
	Client   *kgo.Client
	Outbox   Outbox
	Topic    string
	Recorder Recorder
	Logger   *slog.Logger
	wake     chan struct{}
}

// NewRelay builds an idempotent producer; ordering per key holds across retries.
func NewRelay(brokers []string, topic string) (*Relay, error) {
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.ProducerBatchMaxBytes(16<<20), kgo.RecordDeliveryTimeout(30*time.Second), kgo.DialTimeout(5*time.Second))
	if err != nil {
		return nil, err
	}
	return &Relay{Client: client, Topic: topic, wake: make(chan struct{}, 1)}, nil
}

// Wake asks the relay to look at the outbox now; it never blocks the processor.
func (r *Relay) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Run sends until ctx ends. Failures wait with a growing pause and try again.
func (r *Relay) Run(ctx context.Context) error {
	pause := time.Second
	for {
		sent, err := r.sendBatch(ctx)
		if err != nil {
			r.Logger.Warn("outbox_send_failed", "detail", err.Error(), "retry_in_ms", pause.Milliseconds())
			pause = min(pause*2, 30*time.Second)
		} else {
			pause = time.Second
		}
		if sent > 0 && err == nil {
			continue
		}
		if !r.waitFor(ctx, pause) {
			return ctx.Err()
		}
	}
}

func (r *Relay) waitFor(ctx context.Context, pause time.Duration) bool {
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-r.wake:
	case <-timer.C:
	}
	return true
}

func (r *Relay) sendBatch(ctx context.Context) (int, error) {
	rows, err := r.Outbox.PendingOutbox(ctx, 200)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	records := make([]*kgo.Record, len(rows))
	for i, row := range rows {
		records[i] = r.record(row)
	}
	started := time.Now()
	err = r.Client.ProduceSync(ctx, records...).FirstErr()
	r.Recorder.Produced(len(records), err, started)
	if err != nil {
		return 0, err
	}
	return len(rows), r.Outbox.MarkSent(ctx, rows[len(rows)-1].Seq)
}

func (r *Relay) record(row store.Pending) *kgo.Record {
	headers := []kgo.RecordHeader{
		{Key: "message_id", Value: []byte(row.MessageID)},
		{Key: "kind", Value: []byte("canonical_hazard")},
		{Key: "source", Value: []byte("SATELIT")},
		{Key: "received_at", Value: []byte(row.ReceivedAt.UTC().Format(time.RFC3339Nano))},
		{Key: "correlation_id", Value: []byte(correlation(row))},
		{Key: "content_type", Value: []byte("application/json")},
	}
	if row.TraceParent != "" {
		headers = append(headers, kgo.RecordHeader{Key: "traceparent", Value: []byte(row.TraceParent)})
	}
	return &kgo.Record{Topic: r.Topic, Key: []byte(row.HazardID), Value: row.Payload, Headers: headers}
}

// correlation falls back to the message id for changes no raw record caused, such
// as a fire closed by the watermark.
func correlation(row store.Pending) string {
	if row.CorrelationID != "" {
		return row.CorrelationID
	}
	return "fire-processor-" + row.HazardID
}

// Close releases the producer.
func (r *Relay) Close() { r.Client.Close() }
