package stream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"example.com/akuanaktehat/notifier/internal/alerts"
)

// session is one open stream. sent remembers when each alert was last written, so
// an alert without receipt is written again every Resend interval and no sooner.
type session struct {
	deps   Deps
	who    caller
	writer http.ResponseWriter
	flush  *http.ResponseController
	sent   map[int64]time.Time
}

// serveStream sends every unreceipted alert of the window, then new alerts as they
// are raised, and resends anything still without a receipt.
func (d Deps) serveStream(w http.ResponseWriter, r *http.Request, who caller) {
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	updates, leave := d.Hub.Subscribe(64)
	defer leave()
	s := &session{deps: d, who: who, writer: w, flush: controller, sent: map[int64]time.Time{}}
	d.Logger.Info("alert_stream_opened", "device_id", who.device, "client_id", who.client, "correlation_id", "stream-"+who.device)
	defer d.Logger.Info("alert_stream_closed", "device_id", who.device, "correlation_id", "stream-"+who.device)
	if s.resendDue(r.Context()) != nil {
		return
	}
	s.loop(r.Context(), updates)
}

func (s *session) loop(ctx context.Context, updates <-chan alerts.Alert) {
	resend := time.NewTicker(s.deps.Resend)
	defer resend.Stop()
	heartbeat := time.NewTicker(s.deps.Heartbeat)
	defer heartbeat.Stop()
	for {
		var err error
		select {
		case <-ctx.Done():
			return
		case alert := <-updates:
			err = s.push(alert)
		case <-resend.C:
			err = s.resendDue(ctx)
		case <-heartbeat.C:
			err = s.comment("ping")
		}
		if err != nil {
			return
		}
	}
}

// push writes a new critical alert at once. A regular alert waits for the next
// resend pass, so a burst of regular alerts never fills the connection ahead of a
// critical one.
func (s *session) push(alert alerts.Alert) error {
	if alert.Path != alerts.PathCritical {
		return nil
	}
	return s.send(alert)
}

// resendDue writes every due critical alert and at most RegularBatch regular ones,
// critical first because Pending returns them first.
func (s *session) resendDue(ctx context.Context) error {
	queryCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	pending, err := s.deps.Store.Pending(queryCtx, s.who.device, s.deps.Now().Add(-s.deps.Window), 500)
	if err != nil {
		return s.comment("store_unavailable")
	}
	regular := 0
	for _, alert := range pending {
		if last, ok := s.sent[alert.ID]; ok && s.deps.Now().Sub(last) < s.deps.Resend {
			continue
		}
		if alert.Path != alerts.PathCritical {
			if regular >= s.deps.RegularBatch {
				continue
			}
			regular++
		}
		if err = s.send(alert); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) send(alert alerts.Alert) error {
	data, err := json.Marshal(alert)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(s.writer, "id: %d\nevent: alert\ndata: %s\n\n", alert.ID, data); err != nil {
		return err
	}
	s.sent[alert.ID] = s.deps.Now()
	return s.flush.Flush()
}

func (s *session) comment(text string) error {
	if _, err := fmt.Fprintf(s.writer, ": %s\n\n", text); err != nil {
		return err
	}
	return s.flush.Flush()
}
