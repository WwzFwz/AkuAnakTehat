// Package pump owns the one goroutine that reads the SSE body, so the relay can wait
// on events and timers in a single select.
package pump

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"time"

	"example.com/akuanaktehat/feed-connector/internal/relay"
	"example.com/akuanaktehat/feed-connector/internal/sse"
)

// Opener opens the raw feed body; feed.Client implements it.
type Opener interface {
	Open(ctx context.Context, from int64) (io.ReadCloser, error)
}

// Source adapts an Opener to relay.Source.
type Source struct {
	Opener  Opener
	MaxLine int
	Buffer  int
	Now     func() time.Time
}

// Open starts the reader goroutine. It closes the body when ctx ends, which also
// unblocks a Read that waits on a silent connection.
func (s *Source) Open(ctx context.Context, from int64) (<-chan relay.Item, error) {
	body, err := s.Opener.Open(ctx, from)
	if err != nil {
		return nil, err
	}
	items := make(chan relay.Item, s.Buffer)
	stop := context.AfterFunc(ctx, func() { _ = body.Close() })
	go func() {
		defer close(items)
		defer stop()
		defer body.Close()
		s.read(ctx, sse.NewReader(body, s.MaxLine), items)
	}()
	return items, nil
}

func (s *Source) read(ctx context.Context, reader *sse.Reader, items chan<- relay.Item) {
	for {
		event, err := reader.Next()
		item := relay.Item{Err: err}
		if err == nil {
			item = convert(event, s.Now())
		}
		select {
		case items <- item:
		case <-ctx.Done():
			return
		}
		if item.Err != nil {
			return
		}
	}
}

// convert takes the offset from the SSE id and falls back to the offset in data.
func convert(event sse.Event, receivedAt time.Time) relay.Item {
	offset, err := strconv.ParseInt(event.ID, 10, 64)
	if err != nil {
		var body struct {
			Offset *int64 `json:"offset"`
		}
		if json.Unmarshal(event.Data, &body) != nil || body.Offset == nil {
			return relay.Item{Err: relay.ErrMalformed}
		}
		offset = *body.Offset
	}
	if offset < 0 {
		return relay.Item{Err: relay.ErrMalformed}
	}
	return relay.Item{Event: relay.Event{Offset: offset, Name: event.Name, Data: event.Data, ReceivedAt: receivedAt.UTC()}}
}
