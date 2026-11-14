// Package poller pulls Sensor Pantai through a circuit breaker and routes every item:
// critical events to the fast topic first, valid data to the Aggregator, and contract
// violations aside with their reason. It knows neither HTTP nor Kafka.
package poller

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"example.com/akuanaktehat/sensor-adapter/internal/breaker"
	"example.com/akuanaktehat/sensor-adapter/internal/contract"
	"example.com/akuanaktehat/sensor-adapter/internal/freshness"
)

// Named sensor failures; the sensor adapter wraps them.
var (
	ErrUnavailable  = errors.New("sensor unavailable")
	ErrTruncated    = errors.New("sensor response cut off")
	ErrUnauthorized = errors.New("sensor rejected the token")
	ErrRejected     = errors.New("sensor rejected the request")
)

// RetryAfterError is a 429 with the wait the sensor asked for.
type RetryAfterError struct{ Wait time.Duration }

func (e *RetryAfterError) Error() string {
	return "sensor rate limited, retry after " + e.Wait.String()
}

// Sensor is the HTTP side.
type Sensor interface {
	Observations(ctx context.Context, cursor string, limit int) ([]byte, error)
	Stations(ctx context.Context) ([]byte, error)
}

// Publisher is the Kafka side. Critical must be acknowledged before Ingest is tried.
type Publisher interface {
	Critical(ctx context.Context, messages []Message) error
	Ingest(ctx context.Context, messages []Message) error
}

// Position is where reading stopped and the sensor clock (generated_at) seen there.
// The clock tells a restarted sensor, whose cursors start over, from one with no
// new data, since both answer an old cursor with no items and no next cursor.
type Position struct {
	Cursor      string
	GeneratedAt time.Time
}

// CursorStore keeps the read position between restarts.
type CursorStore interface {
	Load() (Position, error)
	Save(position Position) error
}

// restartTolerance is how far the sensor clock may step back before the sensor is
// taken as restarted. Its generated_at only moves forward while it runs.
const restartTolerance = time.Minute

// Recorder receives the numbers of docs/api/metrics.md.
type Recorder interface {
	Request(outcome string)
	Violation(reason string)
	Status(state breaker.State, dataAge time.Duration)
}

// Tracer opens a span and returns the function that ends it. The poller stays free
// of tracing libraries; a nil Tracer means no spans.
type Tracer interface {
	Start(ctx context.Context, name string) (context.Context, func())
}

// Settings are validated by config.
type Settings struct {
	Interval       time.Duration
	MinGap         time.Duration
	PageSize       int
	StationRefresh time.Duration
	StatusInterval time.Duration
	KafkaBackoff   time.Duration
}

// Poller is the single caller of the sensor: one request in flight at a time, which
// is the bulkhead that keeps a slow sensor from using more than one connection.
type Poller struct {
	Sensor    Sensor
	Publisher Publisher
	Cursor    CursorStore
	Breaker   *breaker.Breaker
	Fresh     *freshness.Tracker
	Limits    contract.Limits
	Settings  Settings
	Recorder  Recorder
	Logger    *slog.Logger
	Now       func() time.Time
	Tracer    Tracer

	network    contract.Network
	stationsAt time.Time
	cursor     string
	// generatedAt is the latest sensor clock delivered, to notice a restarted sensor.
	generatedAt time.Time
	reported    reported
}

// Run polls until ctx ends.
func (p *Poller) Run(ctx context.Context) error {
	position, err := p.Cursor.Load()
	if err != nil {
		p.Logger.Warn("cursor_unreadable", "detail", err.Error())
	}
	p.cursor, p.generatedAt = position.Cursor, position.GeneratedAt
	for {
		wait := p.cycle(ctx)
		p.report(ctx)
		if !sleep(ctx, wait) {
			return ctx.Err()
		}
	}
}

// cycle makes at most one request and returns how long to wait before the next.
func (p *Poller) cycle(ctx context.Context) time.Duration {
	if !p.Breaker.Allow() {
		p.Recorder.Request("short_circuited")
		return p.Settings.Interval
	}
	ctx, end := p.span(ctx, "poll sensor.observations")
	defer end()
	if p.network == nil || p.Now().Sub(p.stationsAt) > p.Settings.StationRefresh {
		p.refreshStations(ctx)
		return p.Settings.MinGap
	}
	body, err := p.Sensor.Observations(ctx, p.cursor, p.Settings.PageSize)
	if err != nil {
		p.failed(ctx, body, err)
		return p.Settings.Interval
	}
	page, err := contract.ParsePage(body)
	if err != nil {
		p.failed(ctx, body, err)
		return p.Settings.Interval
	}
	p.Breaker.Success()
	p.Recorder.Request("ok")
	if p.sensorRestarted(page) {
		return p.Settings.MinGap
	}
	return p.deliver(ctx, page)
}

// sensorRestarted starts reading from the beginning when the sensor clock went back.
// A restarted sensor numbers its cursors from zero, so the stored cursor points past
// all its data and every answer would be empty for good. A cursor stored without a
// clock, by an older adapter, cannot be checked; an empty answer to it is read again
// from the start once, which also learns the clock.
func (p *Poller) sensorRestarted(page contract.Page) bool {
	wentBack := !p.generatedAt.IsZero() && !page.GeneratedAt.IsZero() && page.GeneratedAt.Before(p.generatedAt.Add(-restartTolerance))
	unchecked := p.generatedAt.IsZero() && p.cursor != "" && len(page.Items) == 0 && page.NextCursor == ""
	if !wentBack && !unchecked {
		return false
	}
	p.Logger.Warn("sensor_restarted", "last_generated_at", p.generatedAt, "generated_at", page.GeneratedAt)
	p.cursor, p.generatedAt = "", time.Time{}
	if err := p.Cursor.Save(Position{}); err != nil {
		p.Logger.Warn("cursor_save_failed", "detail", err.Error())
	}
	return true
}

func (p *Poller) refreshStations(ctx context.Context) {
	body, err := p.Sensor.Stations(ctx)
	if err == nil {
		var network contract.Network
		if network, err = contract.ParseStations(body); err == nil {
			p.network, p.stationsAt = network, p.Now()
			p.Breaker.Success()
			p.Recorder.Request("ok")
			return
		}
	}
	p.failed(ctx, nil, err)
}

// failed counts a failed request. A 429 also holds the breaker open for the time the
// sensor asked; a body that arrived broken is set aside so its bytes are kept.
func (p *Poller) failed(ctx context.Context, body []byte, err error) {
	p.Recorder.Request("error")
	p.Breaker.Failure()
	var limited *RetryAfterError
	if errors.As(err, &limited) {
		p.Breaker.Hold(limited.Wait)
	}
	p.Logger.Warn("sensor_request_failed", "detail", err.Error(), "breaker", p.Breaker.Read().State.Name())
	if len(body) > 0 && (errors.Is(err, ErrTruncated) || errors.Is(err, contract.ErrBody)) {
		violation := contract.BodyViolation(body)
		p.Recorder.Violation(violation.Reason)
		if publishErr := p.Publisher.Ingest(ctx, []Message{violationMessage(body, violation, p.Now())}); publishErr != nil {
			p.Logger.Warn("violation_publish_failed", "detail", publishErr.Error())
		}
	}
}

// span covers one polling cycle, so the sensor call and the Kafka records it causes
// share one trace.
func (p *Poller) span(ctx context.Context, name string) (context.Context, func()) {
	if p.Tracer == nil {
		return ctx, func() {}
	}
	return p.Tracer.Start(ctx, name)
}

func sleep(ctx context.Context, wait time.Duration) bool {
	if wait <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
