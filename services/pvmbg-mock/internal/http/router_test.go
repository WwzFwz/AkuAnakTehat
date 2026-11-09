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
	"strings"
	"testing"
	"time"

	"example.com/akuanaktehat/pvmbg-mock/internal/config"
	"example.com/akuanaktehat/pvmbg-mock/internal/domain"
	"example.com/akuanaktehat/pvmbg-mock/internal/observability"
	"example.com/akuanaktehat/pvmbg-mock/internal/simulation"
	"example.com/akuanaktehat/pvmbg-mock/internal/store"
)

const (
	dataToken = "pvmbg_test-token"
	adminKey  = "admin-test-key"
)

type fixture struct {
	handler http.Handler
	data    *store.Memory
	state   *simulation.State
}

func newFixture(adminKeyRequired bool) fixture {
	return newLoggedFixture(adminKeyRequired, io.Discard)
}

func newLoggedFixture(adminKeyRequired bool, logs io.Writer) fixture {
	cfg := config.Config{TokenHash: hashOf(dataToken), AdminHash: hashOf(adminKey), AdminKeyRequired: adminKeyRequired}
	data, state := store.New(), simulation.New()
	handler := New(Dependencies{
		Config: cfg, Data: data, State: state, Metrics: observability.NewMetrics(),
		Logger: slog.New(slog.NewJSONHandler(logs, nil)),
	})
	return fixture{handler: handler, data: data, state: state}
}

func hashOf(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func (f fixture) serve(r *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, r)
	return recorder
}

func reportsRequest(query string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/volcanic-reports"+query, nil)
	r.Header.Set("Authorization", "Bearer "+dataToken)
	return r
}

func adminRequest(path, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("X-Admin-Key", adminKey)
	return r
}

func decodeSnapshot(t *testing.T, recorder *httptest.ResponseRecorder) simulation.Snapshot {
	t.Helper()
	var snapshot simulation.Snapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("body %q: %v", recorder.Body.String(), err)
	}
	return snapshot
}

func enabled(value bool) *bool { return &value }

func TestHealthAnswersDuringOutage(t *testing.T) {
	f := newFixture(true)
	f.state.Outage(enabled(true), "error")

	recorder := f.serve(httptest.NewRequest(http.MethodGet, "/health", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestReadyAnswersWithoutOutage(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(httptest.NewRequest(http.MethodGet, "/ready", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestReadyFailsDuringOutage(t *testing.T) {
	f := newFixture(true)
	f.state.Outage(enabled(true), "hang")

	recorder := f.serve(httptest.NewRequest(http.MethodGet, "/ready", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestReportsRejectMissingToken(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(httptest.NewRequest(http.MethodGet, "/volcanic-reports", nil))

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestReportsRejectWrongToken(t *testing.T) {
	f := newFixture(true)
	r := httptest.NewRequest(http.MethodGet, "/volcanic-reports", nil)
	r.Header.Set("Authorization", "Bearer pvmbg_other-token")

	recorder := f.serve(r)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestReportsRejectAdminKeyAsDataToken(t *testing.T) {
	f := newFixture(true)
	r := httptest.NewRequest(http.MethodGet, "/volcanic-reports", nil)
	r.Header.Set("Authorization", "Bearer "+adminKey)

	recorder := f.serve(r)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestReportsRejectInvalidSince(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(reportsRequest("?since=yesterday"))

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestReportsListOnlyReportsSinceTheGivenTime(t *testing.T) {
	f := newFixture(true)
	f.data.AddReport(domain.VolcanicReport{ReportID: "old", ReportedAt: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)})
	f.data.AddReport(domain.VolcanicReport{ReportID: "new", ReportedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)})

	recorder := f.serve(reportsRequest("?since=2026-10-01T00:00:00Z"))

	var reports []domain.VolcanicReport
	err := json.Unmarshal(recorder.Body.Bytes(), &reports)
	if err != nil || len(reports) != 1 || reports[0].ReportID != "new" {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
}

func TestReportsFailDuringErrorOutage(t *testing.T) {
	f := newFixture(true)
	f.state.Outage(enabled(true), "error")

	recorder := f.serve(reportsRequest(""))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestReportsWriteNothingWhenHangingRequestIsCancelled(t *testing.T) {
	f := newFixture(true)
	f.state.Outage(enabled(true), "hang")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	recorder := f.serve(reportsRequest("").WithContext(ctx))

	if recorder.Body.Len() != 0 {
		t.Fatalf("body %s", recorder.Body.String())
	}
}

func TestReportsFollowTheBreakingMode(t *testing.T) {
	f := newFixture(true)
	f.data.AddReport(domain.VolcanicReport{ReportID: "R1", AlertLevel: "Siaga"})
	f.state.Breaking("rename")

	recorder := f.serve(reportsRequest(""))

	if !strings.Contains(recorder.Body.String(), `"level":"Siaga"`) {
		t.Fatalf("body %s", recorder.Body.String())
	}
}

func TestAdminRejectsMissingKeyWhenRequired(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(httptest.NewRequest(http.MethodPost, "/admin/outage", strings.NewReader(`{"enabled":true}`)))

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestAdminAcceptsMissingKeyWhenNotRequired(t *testing.T) {
	f := newFixture(false)

	recorder := f.serve(httptest.NewRequest(http.MethodPost, "/admin/outage", strings.NewReader(`{"enabled":true}`)))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestAdminRejectsUnknownField(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(adminRequest("/admin/outage", `{"enabled":true,"extra":1}`))

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestAdminRejectsTwoJSONDocuments(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(adminRequest("/admin/outage", `{"enabled":true}{"enabled":false}`))

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestOutageEnablesHangMode(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(adminRequest("/admin/outage", `{"enabled":true,"mode":"hang"}`))

	snapshot := decodeSnapshot(t, recorder)
	if !snapshot.Outage || snapshot.Mode != "hang" {
		t.Fatalf("snapshot %+v", snapshot)
	}
}

func TestOutageEmptyBodyToggles(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(adminRequest("/admin/outage", ""))

	if snapshot := decodeSnapshot(t, recorder); !snapshot.Outage || snapshot.Mode != "error" {
		t.Fatalf("snapshot %+v", snapshot)
	}
}

func TestOutageRejectsUnknownMode(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(adminRequest("/admin/outage", `{"enabled":true,"mode":"slow"}`))

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestSchemaVersionSelectsVersionTwo(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(adminRequest("/admin/schema-version", `{"version":2}`))

	if snapshot := decodeSnapshot(t, recorder); snapshot.SchemaVersion != 2 {
		t.Fatalf("snapshot %+v", snapshot)
	}
}

func TestSchemaVersionRejectsVersionThree(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(adminRequest("/admin/schema-version", `{"version":3}`))

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestSchemaVersionEnabledFalseSelectsVersionOne(t *testing.T) {
	f := newFixture(true)
	f.state.Schema(2)

	recorder := f.serve(adminRequest("/admin/schema-version", `{"enabled":false}`))

	if snapshot := decodeSnapshot(t, recorder); snapshot.SchemaVersion != 1 {
		t.Fatalf("snapshot %+v", snapshot)
	}
}

func TestSchemaVersionEmptyBodyToggles(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(adminRequest("/admin/schema-version", `{}`))

	if snapshot := decodeSnapshot(t, recorder); snapshot.SchemaVersion != 2 {
		t.Fatalf("snapshot %+v", snapshot)
	}
}

func TestSchemaVersionRejectsTwoSelectors(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(adminRequest("/admin/schema-version", `{"version":2,"enabled":true}`))

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestSchemaVersionSetsBreakingMode(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(adminRequest("/admin/schema-version", `{"mode":"type_change"}`))

	if snapshot := decodeSnapshot(t, recorder); snapshot.BreakingMode != "type_change" {
		t.Fatalf("snapshot %+v", snapshot)
	}
}

func TestSchemaVersionRejectsUnknownMode(t *testing.T) {
	f := newFixture(true)

	recorder := f.serve(adminRequest("/admin/schema-version", `{"mode":"shuffle"}`))

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestResponseEchoesValidCorrelationID(t *testing.T) {
	f := newFixture(true)
	r := httptest.NewRequest(http.MethodGet, "/health", nil)
	r.Header.Set("X-Correlation-ID", "corr-123")

	recorder := f.serve(r)

	if got := recorder.Header().Get("X-Correlation-ID"); got != "corr-123" {
		t.Fatalf("correlation id %q", got)
	}
}

func TestResponseReplacesInvalidCorrelationID(t *testing.T) {
	f := newFixture(true)
	r := httptest.NewRequest(http.MethodGet, "/health", nil)
	r.Header.Set("X-Correlation-ID", "has space")

	recorder := f.serve(r)

	if got := recorder.Header().Get("X-Correlation-ID"); !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(got) {
		t.Fatalf("correlation id %q", got)
	}
}
