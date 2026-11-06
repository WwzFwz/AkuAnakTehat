package kafka

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/adapter/kafkaheader"
	"example.com/akuanaktehat/aggregator/internal/worker/catalogload"
	"fmt"
	"github.com/twmb/franz-go/pkg/kgo"
	"time"
)

// CatalogProducer sends catalog records to bnpb.catalog.raw.v1 with acks=all.
type CatalogProducer struct{ client *kgo.Client }

func NewCatalogProducer(brokers []string) (*CatalogProducer, error) {
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.ProducerBatchMaxBytes(kafkaheader.MaxRecordBytes), kgo.RecordDeliveryTimeout(time.Minute))
	if err != nil {
		return nil, fmt.Errorf("invalid Kafka catalog configuration: %w", err)
	}
	return &CatalogProducer{client: client}, nil
}

// Send produces records in batches and returns after the broker acknowledged every one.
func (p *CatalogProducer) Send(ctx context.Context, records []catalogload.Record, correlationID string) error {
	const batch = 1000
	receivedAt := kafkaheader.Stamp(time.Now())
	for start := 0; start < len(records); start += batch {
		end := min(start+batch, len(records))
		kafkaRecords := make([]*kgo.Record, 0, end-start)
		for _, record := range records[start:end] {
			headers := kafkaheader.Builder{}.Add(kafkaheader.MessageID, record.MessageID).Add(kafkaheader.Kind, "catalog_record").
				Add(kafkaheader.Source, "BMKG").Add(kafkaheader.ReceivedAt, receivedAt).Add(kafkaheader.CorrelationID, correlationID)
			kafkaRecords = append(kafkaRecords, &kgo.Record{Topic: kafkaheader.TopicCatalogRaw, Key: []byte(record.HazardID), Value: record.Payload, Headers: headers})
		}
		if err := p.client.ProduceSync(ctx, kafkaRecords...).FirstErr(); err != nil {
			return fmt.Errorf("catalog records %d to %d: %w", start, end, err)
		}
	}
	return nil
}

func (p *CatalogProducer) Close() { p.client.Close() }
