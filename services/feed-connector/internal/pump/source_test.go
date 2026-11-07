package pump

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"example.com/akuanaktehat/feed-connector/internal/relay"
)

type stringOpener string

func (s stringOpener) Open(context.Context, int64) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(string(s))), nil
}

func newSource(body string) *Source {
	return &Source{Opener: stringOpener(body), MaxLine: 1 << 20, Buffer: 4, Now: func() time.Time { return time.Unix(0, 0) }}
}

func collect(t *testing.T, items <-chan relay.Item) []relay.Item {
	t.Helper()
	var all []relay.Item
	for item := range items {
		all = append(all, item)
	}
	return all
}

func TestOpenDeliversEventsThenEndOfStream(t *testing.T) {
	source := newSource("id: 5\nevent: detection\ndata: {}\n\n")

	items, _ := source.Open(context.Background(), 5)
	all := collect(t, items)

	if len(all) != 2 || all[0].Event.Offset != 5 || all[0].Event.Name != "detection" || !errors.Is(all[1].Err, io.EOF) {
		t.Fatalf("items %+v", all)
	}
}

func TestOpenTakesOffsetFromDataWhenIDMissing(t *testing.T) {
	source := newSource("event: heartbeat\ndata: {\"offset\":9}\n\n")

	items, _ := source.Open(context.Background(), 9)
	all := collect(t, items)

	if all[0].Event.Offset != 9 {
		t.Fatalf("items %+v", all)
	}
}

func TestOpenReportsEventWithoutOffset(t *testing.T) {
	source := newSource("event: detection\ndata: {}\n\n")

	items, _ := source.Open(context.Background(), 0)
	all := collect(t, items)

	if !errors.Is(all[0].Err, relay.ErrMalformed) {
		t.Fatalf("items %+v", all)
	}
}

func TestOpenStopsWhenContextEnds(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close()
	source := &Source{Opener: pipeOpener{reader}, MaxLine: 1024, Buffer: 0, Now: time.Now}
	ctx, cancel := context.WithCancel(context.Background())
	items, _ := source.Open(ctx, 0)

	cancel()

	select {
	case <-drained(items):
	case <-time.After(2 * time.Second):
		t.Fatal("reader goroutine did not stop")
	}
}

type pipeOpener struct{ reader *io.PipeReader }

func (p pipeOpener) Open(context.Context, int64) (io.ReadCloser, error) { return p.reader, nil }

func drained(items <-chan relay.Item) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		for range items {
		}
		close(done)
	}()
	return done
}
