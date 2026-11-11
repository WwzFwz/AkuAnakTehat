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

type service struct{ handler http.Handler }

func newService(logs io.Writer) service {
	app := http.NewServeMux()
	app.HandleFunc("GET /v1/hazards/{rest...}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	metrics := NewMetrics()
	log := slog.New(slog.NewJSONHandler(logs, nil))
	return service{handler: Middleware(log, metrics, WithMetricsRoute(metrics, app))}
}

func (s service) serve(r *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	s.handler.ServeHTTP(recorder, r)
	return recorder
}

func (s service) scrape() string {
	return s.serve(httptest.NewRequest(http.MethodGet, "/metrics", nil)).Body.String()
}

func TestRequestsAreCountedUnderTheirRoutePattern(t *testing.T) {
	s := newService(io.Discard)
	s.serve(httptest.NewRequest(http.MethodGet, "/v1/hazards/hz-123", nil))

	body := s.scrape()

	want := `bnpb_http_requests_total{code="418",method="GET",route="/v1/hazards/{rest...}",service="client-api"} 1`
	if !strings.Contains(body, want) || strings.Contains(body, "hz-123") {
		t.Fatalf("missing %s or raw path in\n%s", want, body)
	}
}

func TestUnknownPathsAreCountedAsUnmatched(t *testing.T) {
	s := newService(io.Discard)
	s.serve(httptest.NewRequest(http.MethodGet, "/scan/12345", nil))

	body := s.scrape()

	if !strings.Contains(body, `route="unmatched"`) || strings.Contains(body, "/scan/12345") {
		t.Fatalf("body\n%s", body)
	}
}

func TestRequestLogCarriesTheIncomingTraceID(t *testing.T) {
	var logs bytes.Buffer
	s := newService(&logs)
	r := httptest.NewRequest(http.MethodGet, "/v1/hazards/hz-1", nil)
	r.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")

	s.serve(r)

	if !strings.Contains(logs.String(), `"trace_id":"4bf92f3577b34da6a3ce929d0e0e4736"`) {
		t.Fatalf("logs %s", logs.String())
	}
}

func TestHandlerSeesTheCorrelationID(t *testing.T) {
	var seen string
	handler := Middleware(slog.New(slog.NewJSONHandler(io.Discard, nil)), NewMetrics(),
		http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = ID(r.Context()) }))
	r := httptest.NewRequest(http.MethodGet, "/v1/hazards", nil)
	r.Header.Set("X-Correlation-ID", "corr-77")

	handler.ServeHTTP(httptest.NewRecorder(), r)

	if seen != "corr-77" {
		t.Fatalf("handler saw %q", seen)
	}
}
