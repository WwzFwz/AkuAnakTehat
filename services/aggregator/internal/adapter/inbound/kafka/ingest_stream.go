package kafka

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/adapter/kafkaheader"
	"example.com/akuanaktehat/aggregator/internal/application/ingest"
	"example.com/akuanaktehat/aggregator/internal/observability"
	"fmt"
	"github.com/twmb/franz-go/pkg/kgo"
	"strconv"
	"time"
)

// IngestStreamConfig configures the reader of every ingest topic.
type IngestStreamConfig struct {
	Brokers        []string
	SessionTimeout time.Duration
	MaxPollRecords int
}

// IngestStream reads ingest, catalog, and field report topics with read_committed, so
// records of aborted leader transactions are never seen. Offsets are committed only
// after the worker finished every record of a poll.
type IngestStream struct {
	client  *kgo.Client
	config  IngestStreamConfig
	pending []*kgo.Record
}

func NewIngestStream(config IngestStreamConfig) (*IngestStream, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(config.Brokers...),
		kgo.ConsumerGroup("bnpb-aggregator-ingest"),
		kgo.ConsumeTopics(kafkaheader.TopicIngestRaw, kafkaheader.TopicCatalogRaw, kafkaheader.TopicFieldReports),
		kgo.Balancers(kgo.CooperativeStickyBalancer()),
		kgo.FetchIsolationLevel(kgo.ReadCommitted()),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
		kgo.SessionTimeout(config.SessionTimeout),
		kgo.RebalanceTimeout(60*time.Second),
		kgo.FetchMaxBytes(4*kafkaheader.MaxRecordBytes),
		kgo.FetchMaxPartitionBytes(kafkaheader.MaxRecordBytes+(1<<20)),
		kgo.BrokerMaxReadBytes(4*kafkaheader.MaxRecordBytes+(1<<20)),
		kgo.WithHooks(observability.KafkaHook{}),
	)
	if err != nil {
		return nil, fmt.Errorf("invalid Kafka ingest configuration: %w", err)
	}
	return &IngestStream{client: client, config: config}, nil
}

// Poll returns the next records as messages, in partition order.
func (s *IngestStream) Poll(ctx context.Context) ([]ingest.Message, error) {
	fetches := s.client.PollRecords(ctx, s.config.MaxPollRecords)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var failure error
	fetches.EachError(func(topic string, partition int32, err error) {
		failure = fmt.Errorf("fetch %s/%d: %w", topic, partition, err)
	})
	s.pending = fetches.Records()
	messages := make([]ingest.Message, len(s.pending))
	for i, record := range s.pending {
		messages[i] = toMessage(record)
	}
	return messages, failure
}

// Commit stores the offsets of the last poll and lets a waiting rebalance proceed.
func (s *IngestStream) Commit(ctx context.Context) error {
	defer s.client.AllowRebalance()
	if len(s.pending) == 0 {
		return nil
	}
	err := s.client.CommitRecords(ctx, s.pending...)
	s.pending = nil
	return err
}

// Close leaves the group so partitions move at once.
func (s *IngestStream) Close() {
	s.client.AllowRebalance()
	s.client.Close()
}

func toMessage(record *kgo.Record) ingest.Message {
	header := func(key string) string { return kafkaheader.Lookup(record.Headers, key) }
	message := ingest.Message{
		ID: header(kafkaheader.MessageID), Kind: header(kafkaheader.Kind), Source: header(kafkaheader.Source),
		Endpoint: header(kafkaheader.Endpoint), CorrelationID: header(kafkaheader.CorrelationID),
		ViolationReason: header(kafkaheader.ViolationReason), TraceParent: header(kafkaheader.TraceParent), Payload: record.Value,
		Position: ingest.Position{Stream: fmt.Sprintf("%s/%d", record.Topic, record.Partition), Offset: record.Offset},
	}
	if !kafkaheader.ValidMessageID(message.ID) {
		message.ID = fmt.Sprintf("%s-%d-%d", record.Topic, record.Partition, record.Offset)
	}
	defaultKind(&message, record.Topic)
	message.ReceivedAt = stampOr(header(kafkaheader.ReceivedAt), record.Timestamp)
	message.PollPosition = stampOr(header(kafkaheader.PollPosition), time.Time{})
	message.Truncation = truncationOf(header)
	return message
}

func stampOr(value string, fallback time.Time) time.Time {
	stamp, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return fallback.UTC()
	}
	return stamp.UTC()
}

func truncationOf(header func(string) string) ingest.Truncation {
	size, err := strconv.ParseInt(header(kafkaheader.PayloadSize), 10, 64)
	if err != nil || header(kafkaheader.PayloadSHA256) == "" {
		return ingest.Truncation{}
	}
	return ingest.Truncation{Truncated: true, Size: size, SHA256: header(kafkaheader.PayloadSHA256)}
}

// defaultKind fills the kind of topics that carry only one kind of message.
func defaultKind(message *ingest.Message, topic string) {
	if message.Kind != "" {
		return
	}
	switch topic {
	case kafkaheader.TopicCatalogRaw:
		message.Kind = ingest.KindCatalogRecord
	case kafkaheader.TopicFieldReports:
		message.Kind, message.Source = ingest.KindFieldReport, ingest.SourceFieldReport
	}
}
