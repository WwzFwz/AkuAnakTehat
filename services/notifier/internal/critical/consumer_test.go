package critical

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"example.com/akuanaktehat/notifier/internal/alerts"
	"example.com/akuanaktehat/notifier/internal/contract"
)

const (
	coastal  = "bnpb.coastal.critical.v1"
	dlqTopic = "bnpb.hazard-events.v1.dlq"
	hazardID = "37e12ab2-9343-5719-af7d-6e21e8043fcb"
	valid    = `{"hazard_id":"` + hazardID + `","source":"SENSOR_PANTAI","source_ref_id":"buoy-01|2026-11-14T00:00:00Z",` +
		`"hazard_type":"COASTAL","severity":"AWAS","area_name":"Jawa Tengah","latitude":-7.7,"longitude":109,` +
		`"occurred_at":"2026-11-14T00:00:00Z","attributes":{"critical":true}}`
)

type recordingRaiser struct {
	mu     sync.Mutex
	alerts []alerts.Alert
}

func (r *recordingRaiser) Raise(_ context.Context, a alerts.Alert, _ string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.alerts = append(r.alerts, a)
	return true, nil
}

func (r *recordingRaiser) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.alerts)
}

// memoryOffsets stands in for the Notifier SQLite; a new value is a lost file.
type memoryOffsets struct {
	mu   sync.Mutex
	next map[string]map[int32]int64
}

func (m *memoryOffsets) NextOffsets(_ context.Context, topic string) (map[int32]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := map[int32]int64{}
	for partition, next := range m.next[topic] {
		result[partition] = next
	}
	return result, nil
}

func (m *memoryOffsets) SaveOffset(_ context.Context, at contract.Position) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.next == nil {
		m.next = map[string]map[int32]int64{}
	}
	if m.next[at.Topic] == nil {
		m.next[at.Topic] = map[int32]int64{}
	}
	m.next[at.Topic][at.Partition] = at.Offset + 1
	return nil
}

func newCluster(t *testing.T) *kfake.Cluster {
	t.Helper()
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(3, coastal), kfake.SeedTopics(3, dlqTopic))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)
	return cluster
}

func produce(t *testing.T, cluster *kfake.Cluster, records ...*kgo.Record) {
	t.Helper()
	client, _ := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...))
	defer client.Close()
	if err := client.ProduceSync(context.Background(), records...).FirstErr(); err != nil {
		t.Fatal(err)
	}
}

// runUntil runs one consumer until done reports true or the deadline passes.
func runUntil(t *testing.T, cluster *kfake.Cluster, run testRun, done func() bool) {
	t.Helper()
	consumer, err := New(Settings{Brokers: cluster.ListenAddrs(), Topic: coastal, Group: "test-critical", DLQ: dlqTopic,
		Raiser: run.raiser, Offsets: run.offsets, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Consumed: func(string, int) {}})
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	go func() {
		for ctx.Err() == nil && !done() {
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()
	_ = consumer.Run(ctx)
}

// testRun is one consumer process: its raiser and its SQLite offsets.
type testRun struct {
	raiser  *recordingRaiser
	offsets *memoryOffsets
}

func freshRun() testRun { return testRun{raiser: &recordingRaiser{}, offsets: &memoryOffsets{}} }

func dlqCount(t *testing.T, cluster *kfake.Cluster) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	reader, _ := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...), kgo.ConsumeTopics(dlqTopic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	defer reader.Close()
	return len(reader.PollFetches(ctx).Records())
}

func TestValidCriticalEventBecomesAlert(t *testing.T) {
	cluster := newCluster(t)
	produce(t, cluster, &kgo.Record{Topic: coastal, Key: []byte(hazardID), Value: []byte(valid),
		Headers: []kgo.RecordHeader{{Key: "received_at", Value: []byte("2026-11-14T00:00:01.25Z")}}})
	run := freshRun()

	runUntil(t, cluster, run, func() bool { return run.raiser.count() == 1 })

	a := run.raiser.alerts[0]
	if a.Path != alerts.PathCritical || a.HazardID != hazardID || a.Severity != "AWAS" ||
		!a.ReceivedAt.Equal(time.Date(2026, 11, 14, 0, 0, 1, 250000000, time.UTC)) {
		t.Fatalf("alert %+v", a)
	}
}

func TestInvalidRecordGoesToDLQ(t *testing.T) {
	cluster := newCluster(t)
	produce(t, cluster, &kgo.Record{Topic: coastal, Key: []byte("other-key"), Value: []byte(valid)})
	run := freshRun()

	runUntil(t, cluster, run, func() bool { return false })

	if run.raiser.count() != 0 || dlqCount(t, cluster) != 1 || run.offsets.next[coastal] == nil {
		t.Fatalf("alerts %d offsets %v", run.raiser.count(), run.offsets.next)
	}
}

func TestStoredOffsetIsNotReplayed(t *testing.T) {
	cluster := newCluster(t)
	produce(t, cluster, &kgo.Record{Topic: coastal, Key: []byte(hazardID), Value: []byte(valid)})
	first := freshRun()
	runUntil(t, cluster, first, func() bool { return first.raiser.count() == 1 })
	second := testRun{raiser: &recordingRaiser{}, offsets: first.offsets}

	runUntil(t, cluster, second, func() bool { return false })

	if first.raiser.count() != 1 || second.raiser.count() != 0 {
		t.Fatalf("first %d second %d", first.raiser.count(), second.raiser.count())
	}
}

func TestLostSQLiteReplaysDespiteGroupCommit(t *testing.T) {
	cluster := newCluster(t)
	produce(t, cluster, &kgo.Record{Topic: coastal, Key: []byte(hazardID), Value: []byte(valid)})
	first := freshRun()
	runUntil(t, cluster, first, func() bool { return first.raiser.count() == 1 })
	second := freshRun()

	runUntil(t, cluster, second, func() bool { return second.raiser.count() == 1 })

	if second.raiser.count() != 1 {
		t.Fatalf("event committed to the group was skipped after the file was lost: %d", second.raiser.count())
	}
}
