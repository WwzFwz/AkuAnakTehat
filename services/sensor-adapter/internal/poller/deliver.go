package poller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"example.com/akuanaktehat/sensor-adapter/internal/breaker"
	"example.com/akuanaktehat/sensor-adapter/internal/coastal"
	"example.com/akuanaktehat/sensor-adapter/internal/contract"
	"example.com/akuanaktehat/sensor-adapter/internal/freshness"
)

// Message kinds of docs/api/topics.md, plus the critical alert on the coastal topic.
const (
	KindCanonical = "canonical_hazard"
	KindViolation = "contract_violation"
	KindStatus    = "source_status"
	KindCritical  = "critical_alert"
	sourceKey     = coastal.SourceSensorPantai
)

// Message is one Kafka record without transport details.
type Message struct {
	Key             string
	Value           []byte
	Kind            string
	MessageID       string
	ViolationReason string
	CorrelationID   string
	ReceivedAt      time.Time
}

// routed is one page split by destination.
type routed struct {
	critical []Message
	ingest   []Message
	valid    []contract.Observation
}

// deliver publishes one page. Critical events go first and alone, so the alert path
// never waits behind ordinary data. The cursor moves only after Kafka acknowledged
// everything, so a failure re-reads the page and downstream dedup absorbs repeats.
func (p *Poller) deliver(ctx context.Context, page contract.Page) time.Duration {
	out := p.route(page, p.Now())
	if err := p.Publisher.Critical(ctx, out.critical); err != nil {
		p.Logger.Error("critical_publish_failed", "detail", err.Error(), "count", len(out.critical))
		return p.Settings.KafkaBackoff
	}
	if err := p.Publisher.Ingest(ctx, out.ingest); err != nil {
		p.Logger.Warn("ingest_publish_failed", "detail", err.Error(), "count", len(out.ingest))
		return p.Settings.KafkaBackoff
	}
	p.Fresh.Observe(page.GeneratedAt, out.valid)
	if page.GeneratedAt.After(p.generatedAt) {
		p.generatedAt = page.GeneratedAt
	}
	if page.NextCursor != "" && page.NextCursor != p.cursor {
		p.cursor = page.NextCursor
		if err := p.Cursor.Save(Position{Cursor: p.cursor, GeneratedAt: p.generatedAt}); err != nil {
			p.Logger.Warn("cursor_save_failed", "detail", err.Error())
		}
	}
	if len(page.Items) >= p.Settings.PageSize {
		return p.Settings.MinGap
	}
	return p.Settings.Interval
}

func (p *Poller) route(page contract.Page, receivedAt time.Time) routed {
	check := contract.Check{Stations: p.network, GeneratedAt: page.GeneratedAt, Limits: p.Limits}
	var out routed
	for _, raw := range page.Items {
		obs, violation := contract.Validate(raw, check)
		if violation != nil {
			p.Recorder.Violation(violation.Reason)
			out.ingest = append(out.ingest, violationMessage(raw, *violation, receivedAt))
			continue
		}
		id, payload, err := coastal.Build(obs, p.network[obs.StationID])
		if err != nil {
			continue
		}
		correlation := "sensor-" + safeID(obs.ID)
		out.valid = append(out.valid, obs)
		out.ingest = append(out.ingest, Message{Key: id, Value: payload, Kind: KindCanonical, MessageID: "sensor:" + id,
			CorrelationID: correlation, ReceivedAt: receivedAt})
		if obs.Critical {
			out.critical = append(out.critical, Message{Key: id, Value: payload, Kind: KindCritical,
				MessageID: "critical:" + id, CorrelationID: correlation, ReceivedAt: receivedAt})
		}
	}
	return out
}

func violationMessage(raw []byte, violation contract.Violation, receivedAt time.Time) Message {
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:8])
	return Message{Key: sourceKey, Value: raw, Kind: KindViolation, MessageID: "sensor-violation:" + digest,
		ViolationReason: violation.Reason + ": " + violation.Detail, CorrelationID: "sensor-violation-" + digest,
		ReceivedAt: receivedAt}
}

// safeID keeps the characters allowed in a correlation ID.
func safeID(id string) string {
	out := make([]byte, 0, len(id))
	for i := 0; i < len(id) && len(out) < 100; i++ {
		c := id[i]
		if c == '-' || c == '_' || c == '.' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			out = append(out, c)
		}
	}
	return string(out)
}

// reported remembers the last published status so only changes and a periodic
// heartbeat are sent.
type reported struct {
	state string
	at    time.Time
}

func (p *Poller) report(ctx context.Context) {
	snapshot := p.Breaker.Read()
	status := p.Fresh.Status(snapshot.State != breaker.Closed)
	p.Recorder.Status(snapshot.State, p.Fresh.Age())
	now := p.Now()
	if status.State == p.reported.state && now.Sub(p.reported.at) < p.Settings.StatusInterval {
		return
	}
	value, err := json.Marshal(sourceStatus(status, now))
	if err != nil {
		return
	}
	message := Message{Key: sourceKey, Value: value, Kind: KindStatus, MessageID: "sensor-status:" + now.Format("20060102T150405.000000000"),
		CorrelationID: "sensor-status-" + now.Format("20060102T150405"), ReceivedAt: now}
	if err = p.Publisher.Ingest(ctx, []Message{message}); err != nil {
		p.Logger.Warn("status_publish_failed", "detail", err.Error())
		return
	}
	if status.State != p.reported.state {
		p.Logger.Info("sensor_status_changed", "status", status.State, "reason", status.Reason, "correlation_id", message.CorrelationID)
	}
	p.reported = reported{state: status.State, at: now}
}

func sourceStatus(status freshness.Status, now time.Time) map[string]any {
	body := map[string]any{"source": sourceKey, "status": status.State, "observed_at": now.UTC().Format(time.RFC3339Nano)}
	if status.State != freshness.Healthy {
		body["stale_since"] = status.StaleSince.UTC().Format(time.RFC3339Nano)
		body["reason"] = status.Reason
	}
	return body
}
