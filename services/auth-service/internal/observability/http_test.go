package observability

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func quietLogger() *slog.Logger { return slog.New(slog.NewJSONHandler(io.Discard, nil)) }

func teapot(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }

func serveThrough(log *slog.Logger, handler http.HandlerFunc, r *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	Middleware(log, NewMetrics(), handler).ServeHTTP(recorder, r)
	return recorder
}

func TestMiddlewareEchoesValidCorrelationID(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/oauth/token", nil)
	r.Header.Set("X-Correlation-ID", "corr-123")

	recorder := serveThrough(quietLogger(), teapot, r)

	if got := recorder.Header().Get("X-Correlation-ID"); got != "corr-123" {
		t.Fatalf("correlation id %q", got)
	}
}

func TestMiddlewareReplacesInvalidCorrelationID(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/oauth/token", nil)
	r.Header.Set("X-Correlation-ID", "has space")

	recorder := serveThrough(quietLogger(), teapot, r)

	if got := recorder.Header().Get("X-Correlation-ID"); !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(got) {
		t.Fatalf("correlation id %q", got)
	}
}

func TestMiddlewarePassesCorrelationIDToTheHandler(t *testing.T) {
	var seen string
	r := httptest.NewRequest(http.MethodPost, "/oauth/token", nil)
	r.Header.Set("X-Correlation-ID", "corr-456")

	serveThrough(quietLogger(), func(w http.ResponseWriter, r *http.Request) { seen = ID(r.Context()) }, r)

	if seen != "corr-456" {
		t.Fatalf("handler saw %q", seen)
	}
}

func TestMiddlewareKeepsTheHandlerStatus(t *testing.T) {
	recorder := serveThrough(quietLogger(), teapot, httptest.NewRequest(http.MethodPost, "/oauth/token", nil))

	if recorder.Code != http.StatusTeapot {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestMiddlewareLogsStatusAndCorrelationID(t *testing.T) {
	var logs bytes.Buffer
	r := httptest.NewRequest(http.MethodPost, "/oauth/token", nil)
	r.Header.Set("X-Correlation-ID", "corr-789")

	serveThrough(slog.New(slog.NewJSONHandler(&logs, nil)), teapot, r)

	line := logs.String()
	if !strings.Contains(line, `"correlation_id":"corr-789"`) || !strings.Contains(line, `"status":418`) {
		t.Fatalf("log %s", line)
	}
}

func TestMiddlewareLogsNoAuthorizationHeader(t *testing.T) {
	var logs bytes.Buffer
	r := httptest.NewRequest(http.MethodPost, "/oauth/token", nil)
	r.Header.Set("Authorization", "Bearer secret-value")

	serveThrough(slog.New(slog.NewJSONHandler(&logs, nil)), teapot, r)

	if strings.Contains(logs.String(), "secret-value") {
		t.Fatalf("log %s", logs.String())
	}
}
