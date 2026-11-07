package health

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"
)

// Sender writes one source_status message.
type Sender interface {
	SendStatus(ctx context.Context, body []byte, at time.Time) error
}

// Reporter sends the status when it changes and again every Interval, so the
// Aggregator keeps a fresh last_attempt_at even when nothing changes.
type Reporter struct {
	Tracker  *Tracker
	Sender   Sender
	Interval time.Duration
	Check    time.Duration
	Now      func() time.Time
	Logger   *slog.Logger

	lastState string
	sentAt    time.Time
}

// Run checks the tracker every Check until ctx ends.
func (r *Reporter) Run(ctx context.Context) error {
	ticker := time.NewTicker(r.Check)
	defer ticker.Stop()
	for {
		r.Tick(ctx)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Tick sends the current status if it changed or the interval passed. A failed send
// is tried again on the next tick.
func (r *Reporter) Tick(ctx context.Context) {
	snapshot := r.Tracker.Snapshot()
	now := r.Now()
	if snapshot.State == r.lastState && now.Sub(r.sentAt) < r.Interval {
		return
	}
	body, err := json.Marshal(statusBody(snapshot, now))
	if err == nil {
		err = r.Sender.SendStatus(ctx, body, now)
	}
	if err != nil {
		r.Logger.Warn("status_publish_failed", "detail", err.Error())
		return
	}
	if snapshot.State != r.lastState {
		r.Logger.Info("feed_status_changed", "status", snapshot.State, "reason", snapshot.Reason,
			"correlation_id", "feed-status-"+now.UTC().Format("20060102T150405"))
	}
	r.lastState, r.sentAt = snapshot.State, now
}

func statusBody(snapshot Snapshot, now time.Time) map[string]string {
	body := map[string]string{"source": "SATELIT", "status": snapshot.State, "observed_at": now.UTC().Format(time.RFC3339Nano)}
	if snapshot.State != Healthy {
		body["stale_since"] = snapshot.StaleSince.UTC().Format(time.RFC3339Nano)
		body["reason"] = snapshot.Reason
	}
	return body
}
