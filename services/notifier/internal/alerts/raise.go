package alerts

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"example.com/akuanaktehat/notifier/internal/contract"
)

// Raiser stores an alert and wakes the streams. Both paths go through it, so the
// UNIQUE(hazard_id, severity) row is the single dedup point between them.
type Raiser struct {
	Store  *Store
	Hub    *Hub
	Logger *slog.Logger
	Now    func() time.Time
}

// Raise returns whether the alert is new.
func (r *Raiser) Raise(ctx context.Context, a Alert, correlationID string) (bool, error) {
	a.CreatedAt = r.Now()
	if a.ReceivedAt.IsZero() {
		a.ReceivedAt = a.CreatedAt
	}
	stored, inserted, err := r.Store.Add(ctx, a)
	if err != nil || !inserted {
		return false, err
	}
	r.Hub.Publish(stored)
	r.Logger.Info("alert_raised", "alert_id", stored.ID, "hazard_id", stored.HazardID, "path", stored.Path,
		"severity", stored.Severity, "correlation_id", correlationID)
	return true, nil
}

// RegularSender raises SIAGA and AWAS events of bnpb.hazard-events.v1. It replaces
// the M1 log sender as the Sender of application.Service.
type RegularSender struct{ Raiser *Raiser }

// Send implements application.Sender.
func (s *RegularSender) Send(ctx context.Context, e contract.Event) error {
	hazard, err := json.Marshal(e.Hazard)
	if err != nil {
		return err
	}
	alert := Alert{HazardID: e.HazardID, Severity: e.Hazard.Severity, Path: PathRegular, ReceivedAt: e.Hazard.IngestedAt, Hazard: hazard}
	_, err = s.Raiser.Raise(ctx, alert, e.CorrelationID)
	return err
}
