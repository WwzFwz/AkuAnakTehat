package observability

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// appCalls counts how often the wrapped app was reached.
type appCalls struct{ n int }

func (a *appCalls) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/summary", func(w http.ResponseWriter, _ *http.Request) {
		a.n++
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	return mux
}

func newService(logs io.Writer, app *appCalls) http.Handler {
	metrics := NewMetrics()
	return Middleware(slog.New(slog.NewJSONHandler(logs, nil)), metrics, WithServiceRoutes(metrics, app.handler()))
}

func get(handler http.Handler, path string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func TestHealthAnswersWithoutTheApp(t *testing.T) {
	app := &appCalls{}

	recorder := get(newService(io.Discard, app), "/health")

	if recorder.Code != http.StatusOK || app.n != 0 {
		t.Fatalf("status %d app calls %d", recorder.Code, app.n)
	}
}

func TestReadyDoesNotDependOnTheAggregator(t *testing.T) {
	app := &appCalls{}

	recorder := get(newService(io.Discard, app), "/ready")

	if recorder.Code != http.StatusOK || app.n != 0 {
		t.Fatalf("status %d app calls %d", recorder.Code, app.n)
	}
}

func TestAppRequestsAreCountedUnderTheirPattern(t *testing.T) {
	service := newService(io.Discard, &appCalls{})
	get(service, "/api/summary?range=7d")

	body := get(service, "/metrics").Body.String()

	want := `bnpb_http_requests_total{code="503",method="GET",route="/api/summary",service="analytics-dashboard"} 1`
	if !strings.Contains(body, want) {
		t.Fatalf("missing %s in\n%s", want, body)
	}
}

func TestUnknownPathsAreCountedAsUnmatched(t *testing.T) {
	service := newService(io.Discard, &appCalls{})
	get(service, "/scan/12345")

	body := get(service, "/metrics").Body.String()

	if !strings.Contains(body, `route="unmatched"`) || strings.Contains(body, "/scan/12345") {
		t.Fatalf("body\n%s", body)
	}
}

func TestRequestLogCarriesCorrelationAndTrace(t *testing.T) {
	var logs bytes.Buffer
	request := httptest.NewRequest(http.MethodGet, "/api/summary", nil)
	request.Header.Set("X-Correlation-ID", "corr-9")
	request.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")

	newService(&logs, &appCalls{}).ServeHTTP(httptest.NewRecorder(), request)

	line := logs.String()
	traced := strings.Contains(line, `"trace_id":"4bf92f3577b34da6a3ce929d0e0e4736"`)
	if !strings.Contains(line, `"correlation_id":"corr-9"`) || !traced {
		t.Fatalf("log %s", line)
	}
}
