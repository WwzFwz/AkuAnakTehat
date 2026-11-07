package kafka

import (
	"context"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"example.com/akuanaktehat/feed-connector/internal/relay"
)

// The kfake version that works with franz-go 1.18 has no transaction support, so
// these tests write plain records. They cover how the position is found; the
// transaction itself is exercised against a real broker in Compose.

const topic = "bnpb.satellite.raw.v1"

func newPublisher(t *testing.T, start int64) (*Publisher, *kgo.Client) {
	t.Helper()
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, topic))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)
	publisher, err := New(Options{Brokers: cluster.ListenAddrs(), Topic: topic, TransactionalID: "test-feed", StartOffset: start})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(publisher.Close)
	plain, err := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...), kgo.DefaultProduceTopic(topic))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plain.Close)
	return publisher, plain
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func event(offset int64) relay.Event {
	return relay.Event{Offset: offset, Name: "detection", Data: []byte(`{}`), ReceivedAt: time.Unix(0, 0)}
}

// write stores feed offsets [from, to]; withHeader false drops feed_offset, like
// records the scan must look past.
func write(t *testing.T, p *Publisher, plain *kgo.Client, from, to int64, withHeader bool) {
	t.Helper()
	ctx := testContext(t)
	for offset := from; offset <= to; offset++ {
		record := p.record(ctx, event(offset))
		if !withHeader {
			record.Headers = nil
		}
		if err := plain.ProduceSync(ctx, record).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNextOffsetOfEmptyTopicIsStartOffset(t *testing.T) {
	publisher, _ := newPublisher(t, 7)

	next, err := publisher.NextOffset(testContext(t))

	if err != nil || next != 7 {
		t.Fatalf("next %d err %v", next, err)
	}
}

func TestNextOffsetFollowsLastStoredEvent(t *testing.T) {
	publisher, plain := newPublisher(t, 0)
	write(t, publisher, plain, 0, 2, true)

	next, err := publisher.NextOffset(testContext(t))

	if err != nil || next != 3 {
		t.Fatalf("next %d err %v", next, err)
	}
}

func TestNextOffsetWidensWindowPastRecordsWithoutOffset(t *testing.T) {
	publisher, plain := newPublisher(t, 0)
	write(t, publisher, plain, 0, 9, true)
	write(t, publisher, plain, 10, 109, false)

	next, err := publisher.NextOffset(testContext(t))

	if err != nil || next != 10 {
		t.Fatalf("next %d err %v", next, err)
	}
}

func TestRecordCarriesContractHeaders(t *testing.T) {
	publisher := &Publisher{options: Options{Topic: topic}}

	record := publisher.record(context.Background(), event(4))

	want := map[string]string{"message_id": "feed:4", "feed_offset": "4", "kind": "detection", "source": "SATELIT",
		"correlation_id": "feed-4", "received_at": "1970-01-01T00:00:00Z"}
	for key, value := range want {
		if got := header(record, key); got != value {
			t.Fatalf("header %s = %q, want %q", key, got, value)
		}
	}
}

func header(record *kgo.Record, key string) string {
	for _, h := range record.Headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}
