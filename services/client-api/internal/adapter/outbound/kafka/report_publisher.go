package kafka

import (
	"context"
	"encoding/json"
	"example.com/akuanaktehat/client-api/internal/application"
	"fmt"
	"github.com/twmb/franz-go/pkg/kgo"
	"time"
)

const topic = "bnpb.field-reports.v1"

// ReportPublisher writes field reports with acks=all and an idempotent producer, so
// a 202 is only sent for a report that survives the loss of one broker.
type ReportPublisher struct{ client *kgo.Client }

func NewReportPublisher(brokers []string) (*ReportPublisher, error) {
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.RecordDeliveryTimeout(2*time.Second), kgo.ProducerLinger(0), kgo.DialTimeout(time.Second))
	if err != nil {
		return nil, fmt.Errorf("invalid Kafka configuration: %w", err)
	}
	return &ReportPublisher{client: client}, nil
}

func (p *ReportPublisher) Publish(ctx context.Context, report application.FieldReport, correlationID string) error {
	value, err := json.Marshal(report)
	if err != nil {
		return err
	}
	headers := []kgo.RecordHeader{
		{Key: "message_id", Value: []byte(report.ReportID)},
		{Key: "kind", Value: []byte("field_report")},
		{Key: "source", Value: []byte("FIELD_REPORT")},
		{Key: "received_at", Value: []byte(report.ReceivedAt.UTC().Format(time.RFC3339Nano))},
		{Key: "correlation_id", Value: []byte(correlationID)},
	}
	record := &kgo.Record{Topic: topic, Key: []byte(report.ReportID), Value: value, Headers: headers}
	return p.client.ProduceSync(ctx, record).FirstErr()
}

func (p *ReportPublisher) Close() { p.client.Close() }
