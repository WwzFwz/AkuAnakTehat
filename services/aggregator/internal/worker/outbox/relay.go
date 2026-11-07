package outbox

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

type Relay struct {
	Store               Store
	Publisher           Publisher
	Interval, Retention time.Duration
	BatchSize           int
	Logger              *slog.Logger
}

// Transient failures stop draining. Permanent failures are durably rejected before advancing.
// No database transaction is held while waiting for a broker ACK.
func (r *Relay) Drain(ctx context.Context) error {
	messages, err := r.Store.Pending(ctx, r.BatchSize)
	if err != nil {
		return err
	}
	for _, m := range messages {
		started := time.Now()
		if err = r.Publisher.Publish(ctx, m); err != nil {
			if !errors.Is(err, ErrPermanent) {
				return err
			}
			if err = r.Store.Reject(ctx, m.ID, "event_size_limit"); err != nil {
				return err
			}
			r.Logger.Error("outbox_rejected", "event_id", m.EventID, "hazard_id", m.HazardID, "version", m.Version, "correlation_id", m.CorrelationID, "reason", "event_size_limit")
			continue
		}
		publishLatency := time.Since(started).Milliseconds()
		if err = r.Store.MarkPublished(ctx, m.ID, time.Now().UTC()); err != nil {
			return err
		}
		r.Logger.Info("outbox_published", "event_id", m.EventID, "hazard_id", m.HazardID, "version", m.Version, "correlation_id", m.CorrelationID, "publish_latency_ms", publishLatency)
	}
	return nil
}

// RunAsOwner drains the outbox only while lease is held. The lease is checked
// before every drain, so a holder that froze and woke up stops instead of racing
// the new holder. Publishing stays at-least-once; consumers drop repeated versions.
func (r *Relay) RunAsOwner(ctx context.Context, lease Lease, owned Ownership) {
	for ctx.Err() == nil {
		acquired, err := lease.TryAcquire(ctx)
		if err == nil && acquired {
			owned(lease.Name(), true)
			r.Logger.Info("outbox_relay_acquired", "unit", lease.Name())
			r.drainWhileHeld(ctx, lease)
			lease.Release()
			owned(lease.Name(), false)
			r.Logger.Info("outbox_relay_released", "unit", lease.Name())
		}
		if !sleep(ctx, r.Interval*2) {
			return
		}
	}
}

func (r *Relay) drainWhileHeld(ctx context.Context, lease Lease) {
	cleanup := time.Now()
	for ctx.Err() == nil {
		if err := lease.Check(ctx); err != nil {
			return
		}
		if err := r.Drain(ctx); err != nil && ctx.Err() == nil {
			r.Logger.Warn("outbox_retry", "unit", lease.Name(), "reason", "publish_or_store_unavailable")
		}
		if time.Since(cleanup) >= time.Hour {
			r.cleanup(ctx, lease.Name())
			cleanup = time.Now()
		}
		if !sleep(ctx, r.Interval) {
			return
		}
	}
}

func (r *Relay) cleanup(ctx context.Context, unit string) {
	if _, err := r.Store.DeletePublishedBefore(ctx, time.Now().Add(-r.Retention)); err != nil {
		r.Logger.Warn("outbox_cleanup_failed", "unit", unit)
	}
}

func sleep(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
