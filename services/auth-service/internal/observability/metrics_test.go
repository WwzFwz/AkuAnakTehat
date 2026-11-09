package observability

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type service struct {
	handler http.Handler
}

func newService(log *slog.Logger) service {
	app := http.NewServeMux()
	app.HandleFunc("POST /oauth/token", teapot)
	metrics := NewMetrics()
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

func TestMetricsCountAppRoutesUnderTheirPattern(t *testing.T) {
	s := newService(quietLogger())
	s.serve(httptest.NewRequest(http.MethodPost, "/oauth/token", nil))

	body := s.scrape()

	want := `bnpb_http_requests_total{code="418",method="POST",route="/oauth/token",service="auth-service"} 1`
	if !strings.Contains(body, want) {
		t.Fatalf("missing %s in\n%s", want, body)
	}
}

func TestMetricsLabelUnknownPathsAsUnmatched(t *testing.T) {
	s := newService(quietLogger())
	s.serve(httptest.NewRequest(http.MethodGet, "/scan/12345", nil))

	body := s.scrape()

	if !strings.Contains(body, `route="unmatched"`) || strings.Contains(body, "/scan/12345") {
		t.Fatalf("body\n%s", body)
	}
}

func TestMetricsRouteIsServedNextToTheApp(t *testing.T) {
	s := newService(quietLogger())

	recorder := s.serve(httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "go_goroutines") {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
}

func TestRequestLogCarriesTheIncomingTraceID(t *testing.T) {
	var logs bytes.Buffer
	s := newService(slog.New(slog.NewJSONHandler(&logs, nil)))
	r := httptest.NewRequest(http.MethodPost, "/oauth/token", nil)
	r.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")

	s.serve(r)

	if !strings.Contains(logs.String(), `"trace_id":"4bf92f3577b34da6a3ce929d0e0e4736"`) {
		t.Fatalf("logs %s", logs.String())
	}
}
