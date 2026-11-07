// Package kafka writes sensor messages with an idempotent producer. The coastal
// topic carries critical alerts to the Notifier without touching PostgreSQL.
package kafka

import (
	"context"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"example.com/akuanaktehat/sensor-adapter/internal/poller"
)

// Topics names the two destinations.
type Topics struct {
	Critical string
	Ingest   string
}

// Publisher owns one client for both topics.
type Publisher struct {
	client      *kgo.Client
	topics      Topics
	traceParent func(context.Context) string
	observe     func(topic string, count int, started time.Time, err error)
}

// Options configures the producer.
type Options struct {
	Brokers     []string
	Topics      Topics
	TraceParent func(context.Context) string
	Observe     func(topic string, count int, started time.Time, err error)
}

// New builds an idempotent producer with acks=all, as docs/api/topics.md requires.
func New(options Options) (*Publisher, error) {
	client, err := kgo.NewClient(kgo.SeedBrokers(options.Brokers...), kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.ProducerBatchMaxBytes(16<<20), kgo.RecordDeliveryTimeout(10*time.Second), kgo.ProducerLinger(0),
		kgo.DialTimeout(3*time.Second))
	if err != nil {
		return nil, err
	}
	return &Publisher{client: client, topics: options.Topics, traceParent: options.TraceParent, observe: options.Observe}, nil
}

// Critical sends alerts and waits for every acknowledgement.
func (p *Publisher) Critical(ctx context.Context, messages []poller.Message) error {
	return p.send(ctx, p.topics.Critical, messages)
}

// Ingest sends canonical HazardEvents, violations, and status to the Aggregator.
func (p *Publisher) Ingest(ctx context.Context, messages []poller.Message) error {
	return p.send(ctx, p.topics.Ingest, messages)
}

func (p *Publisher) send(ctx context.Context, topic string, messages []poller.Message) error {
	if len(messages) == 0 {
		return nil
	}
	records := make([]*kgo.Record, len(messages))
	for i, message := range messages {
		records[i] = p.record(ctx, topic, message)
	}
	started := time.Now()
	err := p.client.ProduceSync(ctx, records...).FirstErr()
	p.observe(topic, len(records), started, err)
	return err
}

func (p *Publisher) record(ctx context.Context, topic string, message poller.Message) *kgo.Record {
	headers := []kgo.RecordHeader{
		{Key: "message_id", Value: []byte(message.MessageID)},
		{Key: "kind", Value: []byte(message.Kind)},
		{Key: "source", Value: []byte("SENSOR_PANTAI")},
		{Key: "received_at", Value: []byte(message.ReceivedAt.UTC().Format(time.RFC3339Nano))},
		{Key: "correlation_id", Value: []byte(message.CorrelationID)},
		{Key: "content_type", Value: []byte("application/json")},
	}
	if message.ViolationReason != "" {
		headers = append(headers, kgo.RecordHeader{Key: "violation_reason", Value: []byte(truncate(message.ViolationReason, 1024))})
	}
	if parent := p.traceParent(ctx); parent != "" {
		headers = append(headers, kgo.RecordHeader{Key: "traceparent", Value: []byte(parent)})
	}
	return &kgo.Record{Topic: topic, Key: []byte(message.Key), Value: message.Value, Headers: headers}
}

func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:limit]
}

// Ping reports whether a broker answers.
func (p *Publisher) Ping(ctx context.Context) error { return p.client.Ping(ctx) }

// Close releases the client.
func (p *Publisher) Close() { p.client.Close() }
