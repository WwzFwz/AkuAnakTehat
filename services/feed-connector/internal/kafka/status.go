package kafka

import (
	"context"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

// StatusSender writes source_status messages to bnpb.ingest.raw.v1 with its own
// idempotent producer, outside the feed transactions.
type StatusSender struct {
	client *kgo.Client
	topic  string
}

// NewStatusSender creates the producer; it does not contact Kafka yet.
func NewStatusSender(brokers []string, topic string) (*StatusSender, error) {
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.RecordDeliveryTimeout(10*time.Second), kgo.DialTimeout(5*time.Second))
	if err != nil {
		return nil, err
	}
	return &StatusSender{client: client, topic: topic}, nil
}

// SendStatus writes one status with the headers of docs/api/topics.md.
func (s *StatusSender) SendStatus(ctx context.Context, body []byte, at time.Time) error {
	stamp := at.UTC().Format("20060102T150405.000000000")
	record := &kgo.Record{Topic: s.topic, Key: []byte(sourceSatelit), Value: body, Headers: []kgo.RecordHeader{
		{Key: headerMessageID, Value: []byte("feed-status:" + stamp)},
		{Key: headerKind, Value: []byte("source_status")},
		{Key: headerSource, Value: []byte(sourceSatelit)},
		{Key: headerReceivedAt, Value: []byte(at.UTC().Format(time.RFC3339Nano))},
		{Key: headerCorrelationID, Value: []byte("feed-status-" + at.UTC().Format("20060102T150405"))},
		{Key: headerContentType, Value: []byte("application/json")},
	}}
	return s.client.ProduceSync(ctx, record).FirstErr()
}

// Close releases the producer.
func (s *StatusSender) Close() { s.client.Close() }
