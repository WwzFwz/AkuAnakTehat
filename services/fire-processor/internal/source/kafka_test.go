package source

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
)

const topic = "bnpb.satellite.raw.v1"

func seed(t *testing.T, count int) *kfake.Cluster {
	t.Helper()
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, topic))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)
	client, _ := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...))
	defer client.Close()
	for i := 0; i < count; i++ {
		offset := strconv.Itoa(100 + i)
		record := &kgo.Record{Topic: topic, Value: []byte(`{}`), Headers: []kgo.RecordHeader{
			{Key: "kind", Value: []byte("detection")}, {Key: "feed_offset", Value: []byte(offset)},
			{Key: "received_at", Value: []byte("2026-11-14T00:00:01.5Z")}, {Key: "correlation_id", Value: []byte("feed-" + offset)}}}
		if err := client.ProduceSync(context.Background(), record).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	return cluster
}

func TestFetchStartsAtStoredOffsetAndReadsHeaders(t *testing.T) {
	cluster := seed(t, 3)
	reader, err := New(Options{Brokers: cluster.ListenAddrs(), Topic: topic, Offset: 1, MaxBatch: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	fetched, err := reader.Fetch(ctx)

	first := fetched.Records[0]
	if err != nil || first.KafkaOffset != 1 || first.FeedOffset != 101 || first.Kind != "detection" ||
		first.Trigger.CorrelationID != "feed-101" || first.Trigger.ReceivedAt.IsZero() || fetched.HighWatermark != 3 {
		t.Fatalf("fetched %+v err %v", fetched, err)
	}
}
