package consumer

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"example.com/akuanaktehat/notifier/internal/application"
	"example.com/akuanaktehat/notifier/internal/config"
	"example.com/akuanaktehat/notifier/internal/dedup"
	"example.com/akuanaktehat/notifier/internal/sender"
)

const rebuildTopic = "bnpb.hazard-events.v1"

// consumeUntil runs one consumer process on db until stored reports true.
func consumeUntil(t *testing.T, brokers []string, db *dedup.Store, stored func() bool) {
	t.Helper()
	c := config.Config{Topic: rebuildTopic, DLQ: rebuildTopic + ".dlq", Group: "rebuild-test", Brokers: brokers, Timeout: time.Second, Attempts: 2}
	worker, err := New(c, Parts{Processor: &application.Service{Store: db, Sender: &sender.Log{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}}, Offsets: db, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() {
		for ctx.Err() == nil && !stored() {
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()
	_ = worker.Run(ctx)
}

func openStore(t *testing.T) *dedup.Store {
	t.Helper()
	db, err := dedup.Open(context.Background(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestNewSQLiteFileRebuildsDespiteGroupCommit(t *testing.T) {
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, rebuildTopic, rebuildTopic+".dlq"))
	if err != nil {
		t.Fatal(err)
	}
	defer cluster.Close()
	producer, _ := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...))
	defer producer.Close()
	record := &kgo.Record{Topic: rebuildTopic, Key: []byte("0199a100-0000-7000-8000-000000000002"), Value: []byte(sample)}
	if err = producer.ProduceSync(context.Background(), record).FirstErr(); err != nil {
		t.Fatal(err)
	}
	first := openStore(t)
	consumeUntil(t, cluster.ListenAddrs(), first, func() bool { return rowCount(t, first) == 1 })
	second := openStore(t)

	consumeUntil(t, cluster.ListenAddrs(), second, func() bool { return rowCount(t, second) == 1 })

	if rowCount(t, first) != 1 || rowCount(t, second) != 1 {
		t.Fatalf("first %d second %d: a new file must be rebuilt from Kafka", rowCount(t, first), rowCount(t, second))
	}
}

func rowCount(t *testing.T, db *dedup.Store) int {
	t.Helper()
	var n int
	if err := db.DB.QueryRow("SELECT count(*) FROM processed").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
