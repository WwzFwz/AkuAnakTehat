// Command fire-replay runs a saved Feed Satelit SSE stream through the same engine,
// processor, and SQLite store as fire-processor, without Kafka, and writes the last
// HazardEvent of every fire. It backs the P4.6 comparison and shows that the same
// input always gives the same fires.
//
//	go run ./cmd/fire-replay -in feed.sse -out fires.json -db replay.db
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"example.com/akuanaktehat/fire-processor/internal/fire"
	"example.com/akuanaktehat/fire-processor/internal/processor"
	"example.com/akuanaktehat/fire-processor/internal/store"
	"example.com/akuanaktehat/fire-processor/reference"
)

func main() {
	in := flag.String("in", "", "saved SSE stream")
	out := flag.String("out", "fires.json", "where to write the HazardEvents")
	db := flag.String("db", "replay.db", "SQLite file, created fresh")
	lateness := flag.Duration("lateness", 6*time.Hour, "allowed lateness")
	flag.Parse()
	if err := run(options{in: *in, out: *out, db: *db, lateness: *lateness}); err != nil {
		fmt.Fprintln(os.Stderr, "fire-replay:", err)
		os.Exit(1)
	}
}

type options struct {
	in, out, db string
	lateness    time.Duration
}

func run(o options) error {
	records, err := readStream(o.in)
	if err != nil {
		return err
	}
	_ = os.Remove(o.db)
	ctx := context.Background()
	db, err := store.Open(ctx, o.db)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = process(ctx, db, records, int64(o.lateness/time.Minute)); err != nil {
		return err
	}
	return writeFires(ctx, db, o.out)
}

func process(ctx context.Context, db *store.Store, records []processor.Record, lateness int64) error {
	snapshot, position, err := db.Restore(ctx, lateness)
	if err != nil {
		return err
	}
	provinces, err := reference.Load()
	if err != nil {
		return err
	}
	worker := &processor.Processor{Engine: fire.NewEngine(snapshot, db, provinces), Saver: db, Wake: func() {},
		Recorder: quiet{}, Position: position, Fetcher: &slice{records: records, size: 1000}}
	if err = worker.Run(ctx); !errors.Is(err, io.EOF) {
		return err
	}
	stats, err := db.ReadStats(ctx)
	fmt.Fprintf(os.Stderr, "records %d, fires %v, single detections %d, late detections %d\n",
		len(records), stats.Fires, stats.SingleDetections, stats.LateDetections)
	return err
}

func writeFires(ctx context.Context, db *store.Store, path string) error {
	payloads, err := db.FirePayloads(ctx)
	if err != nil {
		return err
	}
	items := make([]json.RawMessage, len(payloads))
	for i, payload := range payloads {
		items[i] = payload
	}
	data, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// readStream turns the saved SSE text into records in feed order.
func readStream(path string) ([]processor.Record, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	var records []processor.Record
	var current processor.Record
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			current.KafkaOffset = int64(len(records))
			records = append(records, current)
			current = processor.Record{}
		case strings.HasPrefix(line, "id: "):
			current.FeedOffset, _ = strconv.ParseInt(line[4:], 10, 64)
		case strings.HasPrefix(line, "event: "):
			current.Kind = line[7:]
		case strings.HasPrefix(line, "data: "):
			current.Value = []byte(line[6:])
		}
	}
	return records, scanner.Err()
}

// slice serves the records in batches and ends with io.EOF.
type slice struct {
	records []processor.Record
	next    int
	size    int
}

func (s *slice) Fetch(context.Context) (processor.Fetched, error) {
	if s.next >= len(s.records) {
		return processor.Fetched{}, io.EOF
	}
	end := min(s.next+s.size, len(s.records))
	batch := s.records[s.next:end]
	s.next = end
	return processor.Fetched{Records: batch, HighWatermark: int64(len(s.records))}, nil
}

type quiet struct{}

func (quiet) Applied(processor.Batch, int64, time.Time) {}
func (quiet) Invalid()                                  {}
