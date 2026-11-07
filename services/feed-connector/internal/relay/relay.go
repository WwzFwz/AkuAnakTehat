// Package relay moves feed events into Kafka without gaps or duplicates. It knows
// nothing about HTTP or Kafka: both sit behind the Source and Publisher ports.
package relay

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// Event is one feed event with the offset taken from its SSE id.
type Event struct {
	Offset     int64
	Name       string
	Data       []byte
	ReceivedAt time.Time
}

// Item is what a Source delivers: an event, or the error that ended the stream.
type Item struct {
	Event Event
	Err   error
}

// Source opens the feed at offset from (inclusive). The channel closes when the
// stream ends; cancelling ctx stops the stream.
type Source interface {
	Open(ctx context.Context, from int64) (<-chan Item, error)
}

// Publisher stores events atomically and knows the next offset to read.
type Publisher interface {
	NextOffset(ctx context.Context) (int64, error)
	Publish(ctx context.Context, events []Event) error
}

// Recorder receives the numbers shown on the dashboard.
type Recorder interface {
	Published(lastOffset int64, count int)
	Reconnected(reason string)
	Gap()
}

// Settings are validated by config before they reach the relay.
type Settings struct {
	BatchSize     int
	FlushInterval time.Duration
	IdleTimeout   time.Duration
}

// Named endings of a session, used for the reconnect reason.
var (
	ErrIdle        = errors.New("no event within the idle timeout")
	ErrGap         = errors.New("feed skipped an offset")
	ErrStreamEnded = errors.New("feed closed the stream")
	ErrPublish     = errors.New("kafka publish failed")
	ErrMalformed   = errors.New("feed sent an event without a valid offset")
)

// Failures a Source reports, so the backoff can react without knowing HTTP.
var (
	ErrUnauthorized       = errors.New("feed rejected the token")
	ErrTooManyConnections = errors.New("feed allows no more connections")
	ErrUnavailable        = errors.New("feed unavailable")
	ErrBadRequest         = errors.New("feed rejected the request")
)

// Relay reconnects forever until ctx ends.
type Relay struct {
	Source    Source
	Publisher Publisher
	Settings  Settings
	Backoff   *Backoff
	Recorder  Recorder
	Logger    *slog.Logger
}

// Run resumes from the last offset stored in Kafka after every disconnect, so a
// reconnect neither skips nor repeats an event.
func (r *Relay) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		delivered, err := r.connect(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		reason := Reason(err)
		r.Recorder.Reconnected(reason)
		if delivered {
			r.Backoff.Reset()
		}
		wait := r.Backoff.Next(err)
		r.Logger.Warn("feed_reconnect", "reason", reason, "detail", err.Error(), "retry_in_ms", wait.Milliseconds())
		if !sleep(ctx, wait) {
			return ctx.Err()
		}
	}
	return ctx.Err()
}

func (r *Relay) connect(ctx context.Context) (bool, error) {
	next, err := r.Publisher.NextOffset(ctx)
	if err != nil {
		return false, errors.Join(ErrPublish, err)
	}
	r.Logger.Info("feed_connect", "from_offset", next)
	return r.session(ctx, next)
}

func sleep(ctx context.Context, wait time.Duration) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
