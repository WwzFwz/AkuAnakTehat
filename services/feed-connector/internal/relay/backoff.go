package relay

import (
	"errors"
	"time"
)

// Backoff doubles the wait after each failed connection and adds jitter, so a feed
// that comes back is not hit by every client at the same moment.
type Backoff struct {
	Min, Max time.Duration
	// Jitter returns a value in [0, 1). Tests replace it to get exact waits.
	Jitter  func() float64
	current time.Duration
}

// busyFloor is the shortest wait after too_many_connections: the old connection of a
// restarted pod needs a moment before the feed releases its slot.
const busyFloor = 5 * time.Second

// Next returns how long to wait before the next connection attempt.
func (b *Backoff) Next(cause error) time.Duration {
	if b.current < b.Min {
		b.current = b.Min
	}
	base := b.current
	b.current = min(b.current*2, b.Max)
	switch {
	case errors.Is(cause, ErrUnauthorized):
		base = b.Max
	case errors.Is(cause, ErrTooManyConnections):
		base = max(base, busyFloor)
	}
	return base/2 + time.Duration(b.Jitter()*float64(base/2))
}

// Reset is called after a connection delivered events.
func (b *Backoff) Reset() { b.current = b.Min }

// Reason is the bounded label of bnpb_feed_reconnects_total.
func Reason(err error) string {
	reasons := []struct {
		err   error
		label string
	}{
		{ErrIdle, "idle"}, {ErrGap, "gap"}, {ErrStreamEnded, "stream_ended"}, {ErrPublish, "publish_failed"},
		{ErrMalformed, "malformed"}, {ErrUnauthorized, "unauthorized"},
		{ErrTooManyConnections, "too_many_connections"}, {ErrBadRequest, "bad_request"},
		{ErrUnavailable, "unavailable"},
	}
	for _, candidate := range reasons {
		if errors.Is(err, candidate.err) {
			return candidate.label
		}
	}
	return "read_failed"
}

func joinPublish(err error) error { return errors.Join(ErrPublish, err) }
