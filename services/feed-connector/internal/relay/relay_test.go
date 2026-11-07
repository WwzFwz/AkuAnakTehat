package relay

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"
)

// scriptedSource replays one slice of items per connection and records each start.
type scriptedSource struct {
	mu       sync.Mutex
	sessions [][]Item
	opened   []int64
}

func (s *scriptedSource) Open(_ context.Context, from int64) (<-chan Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opened = append(s.opened, from)
	items := make(chan Item, 64)
	if len(s.sessions) > 0 {
		for _, item := range s.sessions[0] {
			items <- item
		}
		s.sessions = s.sessions[1:]
	}
	items <- Item{Err: io.EOF}
	close(items)
	return items, nil
}

type memoryPublisher struct {
	mu      sync.Mutex
	stored  []int64
	batches int
	fail    int
}

func (p *memoryPublisher) NextOffset(context.Context) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return int64(len(p.stored)), nil
}

func (p *memoryPublisher) Publish(_ context.Context, events []Event) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail > 0 {
		p.fail--
		return errors.New("broker down")
	}
	p.batches++
	for _, e := range events {
		p.stored = append(p.stored, e.Offset)
	}
	return nil
}

type countingRecorder struct{ gaps, reconnects int }

func (r *countingRecorder) Published(int64, int) {}
func (r *countingRecorder) Reconnected(string)   { r.reconnects++ }
func (r *countingRecorder) Gap()                 { r.gaps++ }

func events(offsets ...int64) []Item {
	items := make([]Item, len(offsets))
	for i, offset := range offsets {
		items[i] = Item{Event: Event{Offset: offset, Name: "detection"}}
	}
	return items
}

func newRelay(source Source, publisher Publisher, recorder *countingRecorder) *Relay {
	return &Relay{
		Source: source, Publisher: publisher, Recorder: recorder,
		Settings: Settings{BatchSize: 2, FlushInterval: time.Hour, IdleTimeout: time.Hour},
		Backoff:  &Backoff{Min: time.Millisecond, Max: time.Millisecond, Jitter: func() float64 { return 0 }},
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

// runUntil stops the relay once the publisher holds want offsets.
func runUntil(t *testing.T, relay *Relay, publisher *memoryPublisher, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			publisher.mu.Lock()
			done := len(publisher.stored) >= want
			publisher.mu.Unlock()
			if done {
				cancel()
			}
			time.Sleep(time.Millisecond)
		}
	}()
	_ = relay.Run(ctx)
}

func TestRunStoresEveryOffsetOnce(t *testing.T) {
	source := &scriptedSource{sessions: [][]Item{events(0, 1, 2)}}
	publisher := &memoryPublisher{}

	runUntil(t, newRelay(source, publisher, &countingRecorder{}), publisher, 3)

	if len(publisher.stored) != 3 || publisher.stored[2] != 2 {
		t.Fatalf("stored %v", publisher.stored)
	}
}

func TestRunDropsRepeatedOffset(t *testing.T) {
	source := &scriptedSource{sessions: [][]Item{events(0, 0, 1, 1, 2)}}
	publisher := &memoryPublisher{}

	runUntil(t, newRelay(source, publisher, &countingRecorder{}), publisher, 3)

	if len(publisher.stored) != 3 {
		t.Fatalf("stored %v", publisher.stored)
	}
}

func TestRunReconnectsFromMissingOffsetAfterGap(t *testing.T) {
	source := &scriptedSource{sessions: [][]Item{events(0, 1, 3), events(2, 3)}}
	publisher := &memoryPublisher{}
	recorder := &countingRecorder{}

	runUntil(t, newRelay(source, publisher, recorder), publisher, 4)

	if recorder.gaps != 1 || source.opened[1] != 2 || publisher.stored[2] != 2 {
		t.Fatalf("gaps %d opened %v stored %v", recorder.gaps, source.opened, publisher.stored)
	}
}

func TestRunStoresPartialBatchWhenStreamEnds(t *testing.T) {
	source := &scriptedSource{sessions: [][]Item{events(0, 1, 2)}}
	publisher := &memoryPublisher{}

	runUntil(t, newRelay(source, publisher, &countingRecorder{}), publisher, 3)

	if publisher.batches != 2 {
		t.Fatalf("batches %d", publisher.batches)
	}
}

func TestRunRereadsBatchAfterPublishFailure(t *testing.T) {
	source := &scriptedSource{sessions: [][]Item{events(0, 1), events(0, 1)}}
	publisher := &memoryPublisher{fail: 1}

	runUntil(t, newRelay(source, publisher, &countingRecorder{}), publisher, 2)

	if len(publisher.stored) != 2 || source.opened[1] != 0 {
		t.Fatalf("stored %v opened %v", publisher.stored, source.opened)
	}
}

func TestBackoffDoublesUpToMax(t *testing.T) {
	backoff := &Backoff{Min: time.Second, Max: 4 * time.Second, Jitter: func() float64 { return 1 }}

	waits := []time.Duration{backoff.Next(nil), backoff.Next(nil), backoff.Next(nil), backoff.Next(nil)}

	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 4 * time.Second}
	for i := range want {
		if waits[i] != want[i] {
			t.Fatalf("waits %v", waits)
		}
	}
}

func TestBackoffWaitsLongerWhenFeedIsBusy(t *testing.T) {
	backoff := &Backoff{Min: time.Second, Max: time.Minute, Jitter: func() float64 { return 1 }}

	wait := backoff.Next(ErrTooManyConnections)

	if wait != busyFloor {
		t.Fatalf("wait %v", wait)
	}
}

func TestBackoffJitterKeepsAtLeastHalf(t *testing.T) {
	backoff := &Backoff{Min: 2 * time.Second, Max: time.Minute, Jitter: func() float64 { return 0 }}

	wait := backoff.Next(nil)

	if wait != time.Second {
		t.Fatalf("wait %v", wait)
	}
}

func TestReasonNamesKnownFailures(t *testing.T) {
	err := errors.Join(ErrPublish, errors.New("x"))

	reason := Reason(err)

	if reason != "publish_failed" {
		t.Fatalf("reason %q", reason)
	}
}
