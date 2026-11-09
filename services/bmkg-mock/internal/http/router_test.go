package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"example.com/akuanaktehat/bmkg-mock/internal/config"
	"example.com/akuanaktehat/bmkg-mock/internal/domain"
	"example.com/akuanaktehat/bmkg-mock/internal/observability"
	"example.com/akuanaktehat/bmkg-mock/internal/store"
)

const dataKey = "bmkg-test-key"

type fixture struct {
	handler http.Handler
	data    *store.Memory
}

func newFixture() fixture {
	return buildFixture(io.Discard, 0)
}

func newLoggedFixture(logs io.Writer) fixture {
	return buildFixture(logs, 0)
}

// newDelayedFixture holds data requests long enough that only cancellation can end them.
func newDelayedFixture() fixture {
	return buildFixture(io.Discard, time.Hour)
}

func buildFixture(logs io.Writer, delay time.Duration) fixture {
	sum := sha256.Sum256([]byte(dataKey))
	cfg := config.Config{KeyHash: hex.EncodeToString(sum[:]), FixedDelay: delay}
	data := store.New()
	handler := New(Dependencies{
		Config: cfg, Data: data, Metrics: observability.NewMetrics(), Logger: slog.New(slog.NewJSONHandler(logs, nil)),
	})
	return fixture{handler: handler, data: data}
}

func (f fixture) serve(r *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, r)
	return recorder
}

func dataRequest(path string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("X-BMKG-Key", dataKey)
	return r
}

func TestHealthAnswersWithoutKey(t *testing.T) {
	f := newFixture()

	recorder := f.serve(httptest.NewRequest(http.MethodGet, "/health", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestReadyAnswersWithoutKey(t *testing.T) {
	f := newFixture()

	recorder := f.serve(httptest.NewRequest(http.MethodGet, "/ready", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestSeismicEventsRejectMissingKey(t *testing.T) {
	f := newFixture()

	recorder := f.serve(httptest.NewRequest(http.MethodGet, "/seismic-events", nil))

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestTsunamiWarningsRejectWrongKey(t *testing.T) {
	f := newFixture()
	r := httptest.NewRequest(http.MethodGet, "/tsunami-warnings", nil)
	r.Header.Set("X-BMKG-Key", "other-key")

	recorder := f.serve(r)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestSeismicEventsRejectInvalidSince(t *testing.T) {
	f := newFixture()

	recorder := f.serve(dataRequest("/seismic-events?since=yesterday"))

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestSeismicEventsListOnlyEventsSinceTheGivenTime(t *testing.T) {
	f := newFixture()
	f.data.AddSeismic(domain.SeismicEvent{EventID: "old", OccurredAt: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)})
	f.data.AddSeismic(domain.SeismicEvent{EventID: "new", OccurredAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)})

	recorder := f.serve(dataRequest("/seismic-events?since=2026-10-01T00:00:00Z"))

	var events []domain.SeismicEvent
	err := json.Unmarshal(recorder.Body.Bytes(), &events)
	if err != nil || len(events) != 1 || events[0].EventID != "new" {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
}

func TestTsunamiWarningsFilterOnModificationTime(t *testing.T) {
	f := newFixture()
	f.data.SaveWarning(domain.TsunamiWarning{WarningID: "W1", ModifiedAt: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)})
	f.data.SaveWarning(domain.TsunamiWarning{WarningID: "W2", ModifiedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)})

	recorder := f.serve(dataRequest("/tsunami-warnings?since=2026-10-01T00:00:00Z"))

	var warnings []domain.TsunamiWarning
	err := json.Unmarshal(recorder.Body.Bytes(), &warnings)
	if err != nil || len(warnings) != 1 || warnings[0].WarningID != "W2" {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
}

func TestDataRouteWritesNothingWhenRequestIsCancelled(t *testing.T) {
	f := newDelayedFixture()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	recorder := f.serve(dataRequest("/seismic-events").WithContext(ctx))

	if recorder.Body.Len() != 0 {
		t.Fatalf("body %s", recorder.Body.String())
	}
}

func TestResponseEchoesValidCorrelationID(t *testing.T) {
	f := newFixture()
	r := httptest.NewRequest(http.MethodGet, "/health", nil)
	r.Header.Set("X-Correlation-ID", "corr-123")

	recorder := f.serve(r)

	if got := recorder.Header().Get("X-Correlation-ID"); got != "corr-123" {
		t.Fatalf("correlation id %q", got)
	}
}

func TestResponseReplacesInvalidCorrelationID(t *testing.T) {
	f := newFixture()
	r := httptest.NewRequest(http.MethodGet, "/health", nil)
	r.Header.Set("X-Correlation-ID", "has space")

	recorder := f.serve(r)

	if got := recorder.Header().Get("X-Correlation-ID"); !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(got) {
		t.Fatalf("correlation id %q", got)
	}
}
