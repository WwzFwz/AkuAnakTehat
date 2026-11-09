package kafka

import (
	"context"
	"encoding/json"
	"example.com/akuanaktehat/client-api/internal/application"
	"example.com/akuanaktehat/client-api/internal/observability"
	"fmt"
	"github.com/twmb/franz-go/pkg/kgo"
	"time"
)

const topic = "bnpb.field-reports.v1"

// ReportPublisher writes field reports with acks=all and an idempotent producer, so
// a 202 is only sent for a report that survives the loss of one broker.
type ReportPublisher struct {
	client  *kgo.Client
	metrics *observability.Metrics
}

func NewReportPublisher(brokers []string, metrics *observability.Metrics) (*ReportPublisher, error) {
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.RecordDeliveryTimeout(2*time.Second), kgo.ProducerLinger(0), kgo.DialTimeout(time.Second))
	if err != nil {
		return nil, fmt.Errorf("invalid Kafka configuration: %w", err)
	}
	return &ReportPublisher{client: client, metrics: metrics}, nil
}

// Publish sends the report inside a kafka.produce span and passes its traceparent on,
// so the Aggregator worker that stores the report continues the same trace.
func (p *ReportPublisher) Publish(ctx context.Context, report application.FieldReport, correlationID string) error {
	value, err := json.Marshal(report)
	if err != nil {
		return err
	}
	ctx, span := observability.StartProduceSpan(ctx, topic, correlationID)
	record := &kgo.Record{Topic: topic, Key: []byte(report.ReportID), Value: value,
		Headers: reportHeaders(ctx, report, correlationID)}
	err = p.client.ProduceSync(ctx, record).FirstErr()
	observability.EndSpan(span, err)
	p.metrics.ObserveProduced(topic, err)
	return err
}

func reportHeaders(ctx context.Context, report application.FieldReport, correlationID string) []kgo.RecordHeader {
	headers := []kgo.RecordHeader{
		{Key: "message_id", Value: []byte(report.ReportID)},
		{Key: "kind", Value: []byte("field_report")},
		{Key: "source", Value: []byte("FIELD_REPORT")},
		{Key: "received_at", Value: []byte(report.ReceivedAt.UTC().Format(time.RFC3339Nano))},
		{Key: "correlation_id", Value: []byte(correlationID)},
	}
	if traceParent := observability.TraceParent(ctx); traceParent != "" {
		headers = append(headers, kgo.RecordHeader{Key: "traceparent", Value: []byte(traceParent)})
	}
	return headers
}

func (p *ReportPublisher) Close() { p.client.Close() }
