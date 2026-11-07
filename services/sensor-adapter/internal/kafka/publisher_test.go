package kafka

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"example.com/akuanaktehat/sensor-adapter/internal/poller"
)

var topics = Topics{Critical: "bnpb.coastal.critical.v1", Ingest: "bnpb.ingest.raw.v1"}

func newPublisher(t *testing.T) (*Publisher, *kfake.Cluster) {
	t.Helper()
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(3, topics.Critical), kfake.SeedTopics(6, topics.Ingest))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)
	publisher, err := New(Options{Brokers: cluster.ListenAddrs(), Topics: topics,
		TraceParent: func(context.Context) string { return "" }, Observe: func(string, int, time.Time, error) {}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(publisher.Close)
	return publisher, cluster
}

func readOne(t *testing.T, cluster *kfake.Cluster, topic string) *kgo.Record {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	reader, _ := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...), kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	defer reader.Close()
	for ctx.Err() == nil {
		if records := reader.PollFetches(ctx).Records(); len(records) > 0 {
			return records[0]
		}
	}
	t.Fatal("no record")
	return nil
}

func header(record *kgo.Record, key string) string {
	for _, h := range record.Headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}

func TestCriticalGoesToCoastalTopicKeyedByHazard(t *testing.T) {
	publisher, cluster := newPublisher(t)
	message := poller.Message{Key: "h-1", Value: []byte(`{}`), Kind: poller.KindCritical, MessageID: "critical:h-1",
		CorrelationID: "sensor-obs-1", ReceivedAt: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)}

	err := publisher.Critical(context.Background(), []poller.Message{message})

	record := readOne(t, cluster, topics.Critical)
	if err != nil || string(record.Key) != "h-1" || header(record, "kind") != "critical_alert" ||
		header(record, "source") != "SENSOR_PANTAI" || header(record, "received_at") != "2026-11-14T00:00:00Z" {
		t.Fatalf("record %+v err %v", record, err)
	}
}

func TestViolationReasonIsCappedAt1024Bytes(t *testing.T) {
	publisher, cluster := newPublisher(t)
	message := poller.Message{Key: "SENSOR_PANTAI", Value: []byte(`x`), Kind: poller.KindViolation, MessageID: "v",
		ViolationReason: strings.Repeat("r", 3000), CorrelationID: "c", ReceivedAt: time.Now()}

	_ = publisher.Ingest(context.Background(), []poller.Message{message})

	if reason := header(readOne(t, cluster, topics.Ingest), "violation_reason"); len(reason) != 1024 {
		t.Fatalf("reason length %d", len(reason))
	}
}

func TestEmptyBatchSendsNothing(t *testing.T) {
	publisher, _ := newPublisher(t)

	err := publisher.Ingest(context.Background(), nil)

	if err != nil {
		t.Fatal(err)
	}
}
