package relay

import (
	"context"
	"errors"
	"time"
)

// batch holds events read but not yet stored. expected is the offset the next
// event must carry; anything else is a duplicate or a gap.
type batch struct {
	expected  int64
	pending   []Event
	delivered bool
}

// session reads one connection until it ends, flushing on size and on a timer.
func (r *Relay) session(ctx context.Context, from int64) (bool, error) {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	items, err := r.Source.Open(streamCtx, from)
	if err != nil {
		return false, err
	}
	b := &batch{expected: from}
	t := timers{idle: time.NewTimer(r.Settings.IdleTimeout), flush: time.NewTicker(r.Settings.FlushInterval)}
	defer t.idle.Stop()
	defer t.flush.Stop()
	for {
		err = r.step(ctx, b, items, t)
		if err != nil {
			return b.delivered, r.finish(ctx, b, err)
		}
	}
}

// timers end a silent session and flush a partial batch.
type timers struct {
	idle  *time.Timer
	flush *time.Ticker
}

func (r *Relay) step(ctx context.Context, b *batch, items <-chan Item, t timers) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.idle.C:
		return ErrIdle
	case <-t.flush.C:
		return r.flush(ctx, b)
	case item, open := <-items:
		if !open {
			return ErrStreamEnded
		}
		if item.Err != nil {
			return item.Err
		}
		t.idle.Reset(r.Settings.IdleTimeout)
		return r.accept(ctx, b, item.Event)
	}
}

// accept enforces gap-free offsets: a repeated offset is dropped, a skipped one ends
// the session so the next connection asks again from the missing offset.
func (r *Relay) accept(ctx context.Context, b *batch, event Event) error {
	switch {
	case event.Offset < b.expected:
		return nil
	case event.Offset > b.expected:
		r.Recorder.Gap()
		return ErrGap
	}
	b.pending = append(b.pending, event)
	b.expected++
	if len(b.pending) >= r.Settings.BatchSize {
		return r.flush(ctx, b)
	}
	return nil
}

// finish stores what was read before the session ended, so a clean disconnect does
// not throw away events that already arrived.
func (r *Relay) finish(ctx context.Context, b *batch, cause error) error {
	if ctx.Err() != nil || errors.Is(cause, ErrPublish) {
		return cause
	}
	if err := r.flush(ctx, b); err != nil {
		return err
	}
	return cause
}

func (r *Relay) flush(ctx context.Context, b *batch) error {
	if len(b.pending) == 0 {
		return nil
	}
	if err := r.Publisher.Publish(ctx, b.pending); err != nil {
		return joinPublish(err)
	}
	r.Recorder.Published(b.pending[len(b.pending)-1].Offset, len(b.pending))
	b.pending = nil
	b.delivered = true
	return nil
}
