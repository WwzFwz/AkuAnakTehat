package observability

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func scrape(t *testing.T, handler http.Handler) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body, _ := io.ReadAll(recorder.Result().Body)
	return string(body)
}

func TestWrapCountsKnownRoutesByPathAndOthersAsOther(t *testing.T) {
	metrics := NewMetrics()
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	handler := metrics.Wrap(app)

	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/view", nil))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/random/123", nil))
	body := scrape(t, handler)

	for _, want := range []string{`route="/view"`, `route="other"`, `code="418"`, `service="dashboard-updater"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics lack %s:\n%s", want, body)
		}
	}
	if strings.Contains(body, "/random/123") {
		t.Fatal("an unknown path became a route label")
	}
}

func TestConsumedCountsRecordsPerTopicAndOutcome(t *testing.T) {
	metrics := NewMetrics()

	metrics.Consumed("bnpb.hazard-events.v1", "ok")
	metrics.Consumed("bnpb.hazard-events.v1", "ok")
	body := scrape(t, metrics.Wrap(http.NotFoundHandler()))

	want := `bnpb_kafka_records_consumed_total{outcome="ok",service="dashboard-updater",topic="bnpb.hazard-events.v1"} 2`
	if !strings.Contains(body, want) {
		t.Fatalf("missing %s in:\n%s", want, body)
	}
}

func TestWrapServesMetricsWithoutCallingTheApp(t *testing.T) {
	called := false
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true })

	body := scrape(t, NewMetrics().Wrap(app))

	if called || !strings.Contains(body, "go_goroutines") {
		t.Fatalf("called=%v body=%s", called, body)
	}
}
