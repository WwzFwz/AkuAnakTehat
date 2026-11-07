package processor_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"example.com/akuanaktehat/fire-processor/internal/fire"
	"example.com/akuanaktehat/fire-processor/internal/processor"
	"example.com/akuanaktehat/fire-processor/internal/store"
)

// stream is a fixed list of raw records served in batches from a position.
type stream struct {
	records []processor.Record
	next    int
	size    int
	stopAt  int
}

func (s *stream) Fetch(ctx context.Context) (processor.Fetched, error) {
	if s.next >= len(s.records) || (s.stopAt > 0 && s.next >= s.stopAt) {
		return processor.Fetched{}, context.Canceled
	}
	end := min(s.next+s.size, len(s.records))
	batch := s.records[s.next:end]
	s.next = end
	return processor.Fetched{Records: batch, HighWatermark: int64(len(s.records))}, nil
}

type quiet struct{}

func (quiet) Applied(processor.Batch, int64, time.Time) {}
func (quiet) Invalid()                                  {}

type area struct{}

func (area) Nearest(float64, float64) string { return "Riau" }

// syntheticFeed builds a reproducible stream: clustered detections from three
// satellites, some low confidence, late arrivals, repeats, updates, retracts, and
// heartbeats, the behaviours seen on the practice feed.
func syntheticFeed(count int) []processor.Record {
	random := rand.New(rand.NewPCG(7, 11))
	var records []processor.Record
	var keys []string
	add := func(kind, value string) {
		offset := int64(len(records))
		records = append(records, processor.Record{KafkaOffset: offset, FeedOffset: offset, Kind: kind, Value: []byte(value)})
	}
	for i := 0; i < count; i++ {
		switch roll := random.IntN(100); {
		case roll < 6 && len(keys) > 0:
			add("retract", fmt.Sprintf(`{"key":%q}`, keys[random.IntN(len(keys))]))
		case roll < 14 && len(keys) > 0:
			add("update", fmt.Sprintf(`{"key":%q,"changes":{"frp":%.2f,"confidence":%q}}`, keys[random.IntN(len(keys))],
				random.Float64()*40, []string{"l", "n", "h"}[random.IntN(3)]))
		case roll < 17:
			add("heartbeat", fmt.Sprintf(`{"virtual_now":"%s"}`, time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC).
				Add(time.Duration(i)*time.Minute).Format(time.RFC3339)))
		default:
			value, key := syntheticDetection(random, i)
			keys = append(keys, key)
			add("detection", value)
			if random.IntN(20) == 0 {
				add("detection", value)
			}
		}
	}
	return records
}

func syntheticDetection(random *rand.Rand, i int) (string, string) {
	minute := i/2 - random.IntN(300)
	if random.IntN(40) == 0 {
		minute -= 600
	}
	minute = max(minute, 0)
	day := 13 + minute/1440
	hhmm := (minute%1440)/60*100 + minute%60
	lat := 1.0 + float64(random.IntN(4))*0.2 + random.Float64()*0.02
	lon := 101.0 + random.Float64()*0.02
	satellite := []string{"N", "N20", "N21"}[random.IntN(3)]
	confidence := []string{"l", "n", "n", "h"}[random.IntN(4)]
	date := fmt.Sprintf("2026-11-%02d", day)
	key := fmt.Sprintf("%s|%s|%d|%.5f|%.5f", satellite, date, hhmm, lat, lon)
	value := fmt.Sprintf(`{"detection":{"satellite":%q,"acq_date":%q,"acq_time":%d,"latitude":%.5f,"longitude":%.5f,`+
		`"confidence":%q,"frp":%.2f}}`, satellite, date, hhmm, lat, lon, confidence, random.Float64()*30)
	return value, key
}

// runUntil processes records with a fresh engine restored from path, stopping at stopAt.
func runUntil(t *testing.T, path string, records []processor.Record, stopAt int) *store.Store {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	snapshot, position, err := db.Restore(ctx, 360)
	if err != nil {
		t.Fatal(err)
	}
	worker := &processor.Processor{Engine: fire.NewEngine(snapshot, db, area{}), Saver: db, Wake: func() {},
		Recorder: quiet{}, Position: position,
		Fetcher: &stream{records: records, next: int(position.KafkaOffset), size: 37, stopAt: stopAt}}
	if err = worker.Run(ctx); err != context.Canceled {
		t.Fatalf("run: %v", err)
	}
	return db
}

// finalEvents is the last payload sent for every hazard, which is what the
// Aggregator ends up storing.
func finalEvents(t *testing.T, db *store.Store) map[string]string {
	t.Helper()
	rows, err := db.PendingOutbox(context.Background(), 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Seq < rows[j].Seq })
	last := map[string]string{}
	for _, row := range rows {
		last[row.HazardID] = string(row.Payload)
	}
	return last
}

func TestCrashAndRestoreGivesTheSameFires(t *testing.T) {
	records := syntheticFeed(2500)
	dir := t.TempDir()
	whole := finalEvents(t, runUntil(t, filepath.Join(dir, "whole.db"), records, 0))
	crashed := filepath.Join(dir, "crashed.db")
	first := runUntil(t, crashed, records, 900)
	first.Close()

	resumed := finalEvents(t, runUntil(t, crashed, records, 0))

	if len(whole) == 0 || len(whole) != len(resumed) {
		t.Fatalf("hazards whole %d resumed %d", len(whole), len(resumed))
	}
	for id, payload := range whole {
		if resumed[id] != payload {
			t.Fatalf("hazard %s differs:\n%s\n%s", id, payload, resumed[id])
		}
	}
}

func TestReplayedRecordsDoNotChangeTheResult(t *testing.T) {
	records := syntheticFeed(1000)
	repeated := append(append([]processor.Record{}, records...), records[500:]...)
	for i := range repeated {
		repeated[i].KafkaOffset = int64(i)
	}
	dir := t.TempDir()

	once := finalEvents(t, runUntil(t, filepath.Join(dir, "once.db"), records, 0))
	twice := finalEvents(t, runUntil(t, filepath.Join(dir, "twice.db"), repeated, 0))

	if len(once) != len(twice) {
		t.Fatalf("hazards once %d twice %d", len(once), len(twice))
	}
	for id, payload := range once {
		if twice[id] != payload {
			t.Fatalf("hazard %s differs", id)
		}
	}
}
