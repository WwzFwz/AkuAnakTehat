package publish

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"example.com/akuanaktehat/fire-processor/internal/store"
)

const topic = "bnpb.ingest.raw.v1"

type memoryOutbox struct {
	mu   sync.Mutex
	rows []store.Pending
	sent chan int64
}

func (m *memoryOutbox) PendingOutbox(context.Context, int) ([]store.Pending, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]store.Pending(nil), m.rows...), nil
}

func (m *memoryOutbox) MarkSent(_ context.Context, seq int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var left []store.Pending
	for _, row := range m.rows {
		if row.Seq > seq {
			left = append(left, row)
		}
	}
	m.rows = left
	m.sent <- seq
	return nil
}

type noRecorder struct{}

func (noRecorder) Produced(int, error, time.Time) {}

func row(seq int64, hazard, message string) store.Pending {
	return store.Pending{Seq: seq, HazardID: hazard, MessageID: message, Payload: []byte(`{"n":` + message[len(message)-1:] + `}`),
		ReceivedAt: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC), CorrelationID: "feed-" + message}
}

func TestRelaySendsRowsInOrderThenMarksThemSent(t *testing.T) {
	cluster, _ := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(6, topic))
	defer cluster.Close()
	relay, err := NewRelay(cluster.ListenAddrs(), topic)
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	outbox := &memoryOutbox{rows: []store.Pending{row(1, "h-1", "fire:a:1"), row(2, "h-1", "fire:a:2")}, sent: make(chan int64, 4)}
	relay.Outbox, relay.Recorder, relay.Logger = outbox, noRecorder{}, slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go func() { _ = relay.Run(ctx) }()

	sent := <-outbox.sent

	records := consume(t, ctx, cluster, 2)
	if sent != 2 || string(records[0].Key) != "h-1" || headerOf(records[0], "message_id") != "fire:a:1" ||
		headerOf(records[1], "message_id") != "fire:a:2" || headerOf(records[0], "kind") != "canonical_hazard" {
		t.Fatalf("sent %d records %+v", sent, records)
	}
}

func consume(t *testing.T, ctx context.Context, cluster *kfake.Cluster, want int) []*kgo.Record {
	t.Helper()
	reader, _ := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...), kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	defer reader.Close()
	var records []*kgo.Record
	for len(records) < want && ctx.Err() == nil {
		records = append(records, reader.PollFetches(ctx).Records()...)
	}
	return records
}

func headerOf(record *kgo.Record, key string) string {
	for _, h := range record.Headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}
