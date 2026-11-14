package poller

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"example.com/akuanaktehat/sensor-adapter/internal/breaker"
	"example.com/akuanaktehat/sensor-adapter/internal/contract"
	"example.com/akuanaktehat/sensor-adapter/internal/freshness"
)

const stations = `{"items":[{"station_id":"stn-a","province":"Jawa Tengah","latitude":-7.7,"longitude":109}]}`

func item(id, quality string, critical bool) string {
	flag := "false"
	if critical {
		flag = "true"
	}
	return `{"observation_id":"` + id + `","station_id":"stn-a","observed_at":"2026-11-14T00:00:00Z",` +
		`"sea_level_anomaly_m":0.4,"wave_height_m":1,"quality":"` + quality + `","critical":` + flag + `}`
}

func page(items ...string) string {
	return `{"items":[` + strings.Join(items, ",") + `],"next_cursor":"c2","generated_at":"2026-11-14T00:00:30Z"}`
}

type fakeSensor struct {
	body     string
	err      error
	requests int
}

func (f *fakeSensor) Observations(context.Context, string, int) ([]byte, error) {
	f.requests++
	return []byte(f.body), f.err
}

func (f *fakeSensor) Stations(context.Context) ([]byte, error) { return []byte(stations), nil }

type fakePublisher struct {
	order    []string
	critical []Message
	ingest   []Message
	fail     error
}

func (f *fakePublisher) Critical(_ context.Context, m []Message) error {
	if len(m) > 0 {
		f.order = append(f.order, "critical")
	}
	f.critical = append(f.critical, m...)
	return f.fail
}

func (f *fakePublisher) Ingest(_ context.Context, m []Message) error {
	f.order = append(f.order, "ingest")
	f.ingest = append(f.ingest, m...)
	return f.fail
}

type memoryCursor struct {
	value       string
	generatedAt time.Time
}

func (m *memoryCursor) Load() (Position, error) {
	return Position{Cursor: m.value, GeneratedAt: m.generatedAt}, nil
}

func (m *memoryCursor) Save(p Position) error {
	m.value, m.generatedAt = p.Cursor, p.GeneratedAt
	return nil
}

// scriptedSensor answers with the next body each time and records the cursors asked for.
type scriptedSensor struct {
	bodies  []string
	cursors []string
}

func (s *scriptedSensor) Observations(_ context.Context, c string, _ int) ([]byte, error) {
	s.cursors = append(s.cursors, c)
	body := s.bodies[0]
	if len(s.bodies) > 1 {
		s.bodies = s.bodies[1:]
	}
	return []byte(body), nil
}

func (s *scriptedSensor) Stations(context.Context) ([]byte, error) { return []byte(stations), nil }

func TestRestartedSensorIsReadFromTheStart(t *testing.T) {
	sensor := &scriptedSensor{bodies: []string{
		`{"items":[],"next_cursor":null,"generated_at":"2026-11-12T01:15:56Z"}`,
		`{"items":[],"next_cursor":"c1","generated_at":"2026-11-12T01:16:00Z"}`,
	}}
	p, _, stored := newPoller(sensor, &fakePublisher{})
	p.cursor, p.generatedAt = "eyJvIjozMzE0fQ", time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)
	warm(p)

	p.cycle(context.Background())
	p.cycle(context.Background())

	if len(sensor.cursors) != 2 || sensor.cursors[0] != "eyJvIjozMzE0fQ" || sensor.cursors[1] != "" {
		t.Fatalf("cursors asked %q; want the stored cursor, then the start", sensor.cursors)
	}
	if stored.value != "c1" {
		t.Fatalf("stored cursor %q; want reading to go on from the new sensor", stored.value)
	}
}

func TestCursorWithoutAClockIsCheckedFromTheStartOnce(t *testing.T) {
	empty := `{"items":[],"next_cursor":null,"generated_at":"2026-11-12T01:15:56Z"}`
	sensor := &scriptedSensor{bodies: []string{empty, empty, empty}}
	p, _, _ := newPoller(sensor, &fakePublisher{})
	p.cursor = "eyJvIjozMzE0fQ"
	warm(p)

	for i := 0; i < 3; i++ {
		p.cycle(context.Background())
	}

	if sensor.cursors[0] != "eyJvIjozMzE0fQ" || sensor.cursors[1] != "" || sensor.cursors[2] != "" {
		t.Fatalf("cursors asked %q; want the old cursor, then the start, then no second reset", sensor.cursors)
	}
}

func TestQuietSensorKeepsItsCursor(t *testing.T) {
	sensor := &scriptedSensor{bodies: []string{`{"items":[],"next_cursor":null,"generated_at":"2026-11-12T09:00:30Z"}`}}
	p, _, _ := newPoller(sensor, &fakePublisher{})
	p.cursor, p.generatedAt = "eyJvIjozMzE0fQ", time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)
	warm(p)

	p.cycle(context.Background())
	p.cycle(context.Background())

	if sensor.cursors[1] != "eyJvIjozMzE0fQ" {
		t.Fatalf("cursors asked %q; a sensor with no new data must keep the cursor", sensor.cursors)
	}
}

type silentRecorder struct{ outcomes []string }

func (s *silentRecorder) Request(outcome string)              { s.outcomes = append(s.outcomes, outcome) }
func (s *silentRecorder) Violation(string)                    {}
func (s *silentRecorder) Status(breaker.State, time.Duration) {}

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func newPoller(sensor Sensor, publisher Publisher) (*Poller, *clock, *memoryCursor) {
	c := &clock{now: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)}
	cursor := &memoryCursor{}
	return &Poller{
		Sensor: sensor, Publisher: publisher, Cursor: cursor, Recorder: &silentRecorder{}, Now: c.Now,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Breaker: breaker.New(breaker.Settings{FailureThreshold: 3, OpenMin: 5 * time.Second, OpenMax: time.Minute, Jitter: func() float64 { return 0.5 }, Now: c.Now}),
		Fresh:   freshness.New(time.Minute, c.Now),
		Limits: contract.Limits{SeaLevelMin: -20, SeaLevelMax: 20, WaveMax: 30, FutureTolerance: time.Minute,
			Qualities: map[string]bool{"ok": true, "suspect": true}},
		Settings: Settings{Interval: time.Second, MinGap: 100 * time.Millisecond, PageSize: 100, StationRefresh: time.Hour,
			StatusInterval: time.Minute, KafkaBackoff: time.Second},
	}, c, cursor
}

// warm loads the station list, which takes the first cycle.
func warm(p *Poller) { p.cycle(context.Background()) }

func TestCriticalEventIsPublishedBeforeOrdinaryData(t *testing.T) {
	publisher := &fakePublisher{}
	p, _, _ := newPoller(&fakeSensor{body: page(item("o1", "ok", false), item("o2", "suspect", true))}, publisher)
	warm(p)

	p.cycle(context.Background())

	if len(publisher.critical) != 1 || publisher.order[0] != "critical" || len(publisher.ingest) != 2 {
		t.Fatalf("order %v critical %d ingest %d", publisher.order, len(publisher.critical), len(publisher.ingest))
	}
}

func TestContractViolationIsSetAsideWithReason(t *testing.T) {
	publisher := &fakePublisher{}
	p, _, _ := newPoller(&fakeSensor{body: page(item("o1", "great", true))}, publisher)
	warm(p)

	p.cycle(context.Background())

	if len(publisher.critical) != 0 || publisher.ingest[0].Kind != KindViolation ||
		!strings.HasPrefix(publisher.ingest[0].ViolationReason, contract.ReasonBadQuality) {
		t.Fatalf("critical %d ingest %+v", len(publisher.critical), publisher.ingest)
	}
}

func TestCursorMovesOnlyAfterKafkaAcknowledged(t *testing.T) {
	publisher := &fakePublisher{fail: errors.New("broker down")}
	p, _, cursor := newPoller(&fakeSensor{body: page(item("o1", "ok", true))}, publisher)
	warm(p)

	p.cycle(context.Background())

	if cursor.value != "" {
		t.Fatalf("cursor saved after failed publish: %q", cursor.value)
	}
}

func TestOpenBreakerStopsRequestsToSensor(t *testing.T) {
	sensor := &fakeSensor{err: ErrUnavailable}
	p, _, _ := newPoller(sensor, &fakePublisher{})
	warm(p)
	for i := 0; i < 3; i++ {
		p.cycle(context.Background())
	}

	for i := 0; i < 50; i++ {
		p.cycle(context.Background())
	}

	if sensor.requests != 3 {
		t.Fatalf("requests %d while breaker open", sensor.requests)
	}
}

func TestBreakerRecoversWithoutIntervention(t *testing.T) {
	sensor := &fakeSensor{err: ErrUnavailable}
	publisher := &fakePublisher{}
	p, c, _ := newPoller(sensor, publisher)
	warm(p)
	for i := 0; i < 3; i++ {
		p.cycle(context.Background())
	}
	sensor.err, sensor.body = nil, page(item("o1", "ok", false))
	c.now = c.now.Add(10 * time.Second)

	p.cycle(context.Background())

	if p.Breaker.Read().State != breaker.Closed || len(publisher.ingest) != 1 {
		t.Fatalf("state %v ingest %d", p.Breaker.Read().State, len(publisher.ingest))
	}
}

func TestTruncatedBodyIsKeptAndCountedAsFailure(t *testing.T) {
	publisher := &fakePublisher{}
	p, _, _ := newPoller(&fakeSensor{body: `{"items":[{"observation_id":"o`}, publisher)
	warm(p)

	p.cycle(context.Background())

	if len(publisher.ingest) != 1 || !strings.HasPrefix(publisher.ingest[0].ViolationReason, contract.ReasonTruncatedBody) ||
		p.Breaker.Read().Failures != 1 {
		t.Fatalf("ingest %+v failures %d", publisher.ingest, p.Breaker.Read().Failures)
	}
}

func TestRetryAfterHoldsTheBreaker(t *testing.T) {
	sensor := &fakeSensor{err: &RetryAfterError{Wait: 30 * time.Second}}
	p, c, _ := newPoller(sensor, &fakePublisher{})
	warm(p)
	p.cycle(context.Background())
	c.now = c.now.Add(10 * time.Second)

	p.cycle(context.Background())

	if sensor.requests != 1 {
		t.Fatalf("requests %d during Retry-After", sensor.requests)
	}
}

func TestStatusChangeIsPublished(t *testing.T) {
	publisher := &fakePublisher{}
	p, _, _ := newPoller(&fakeSensor{err: ErrUnavailable}, publisher)
	warm(p)
	for i := 0; i < 3; i++ {
		p.cycle(context.Background())
	}

	p.report(context.Background())

	last := publisher.ingest[len(publisher.ingest)-1]
	if last.Kind != KindStatus || !strings.Contains(string(last.Value), `"status":"DOWN"`) ||
		!strings.Contains(string(last.Value), "stale_since") {
		t.Fatalf("status %s", last.Value)
	}
}
