package observability

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

// answering records the request it saw and answers with status, or fails when status is 0.
type answering struct {
	status int
	seen   *http.Request
}

func (a *answering) RoundTrip(r *http.Request) (*http.Response, error) {
	a.seen = r
	if a.status == 0 {
		return nil, errors.New("connection refused")
	}
	return &http.Response{StatusCode: a.status, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}}, nil
}

func call(base *answering, metrics *Metrics, ctx context.Context) {
	transport := Transport{Base: base, Metrics: metrics, Dependency: "aggregator"}
	request := httptest.NewRequest(http.MethodGet, "http://aggregator-gateway:9000/internal/analytics/summary", nil)
	if resp, err := transport.RoundTrip(request.WithContext(ctx)); err == nil {
		resp.Body.Close()
	}
}

func scrape(metrics *Metrics) string {
	recorder := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return recorder.Body.String()
}

func requestContext() context.Context {
	traceID, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	spanID, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	parent := trace.SpanContextConfig{TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled}
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(parent))
	return context.WithValue(ctx, contextKey{}, "corr-5")
}

func TestCallCarriesTheTraceToTheAggregator(t *testing.T) {
	base := &answering{status: http.StatusOK}

	call(base, NewMetrics(), requestContext())

	if got := base.seen.Header.Get("traceparent"); !strings.Contains(got, "4bf92f3577b34da6a3ce929d0e0e4736") {
		t.Fatalf("traceparent %q", got)
	}
}

func TestCallCarriesTheCorrelationID(t *testing.T) {
	base := &answering{status: http.StatusOK}

	call(base, NewMetrics(), requestContext())

	if got := base.seen.Header.Get("X-Correlation-ID"); got != "corr-5" {
		t.Fatalf("correlation id %q", got)
	}
}

func TestSuccessfulCallIsCounted(t *testing.T) {
	metrics := NewMetrics()

	call(&answering{status: http.StatusOK}, metrics, context.Background())

	want := `bnpb_outbound_requests_total{dependency="aggregator",operation="analytics",outcome="ok",` +
		`service="analytics-dashboard"} 1`
	if body := scrape(metrics); !strings.Contains(body, want) {
		t.Fatalf("missing %s in\n%s", want, body)
	}
}

func TestUnavailableAggregatorIsAFailedCall(t *testing.T) {
	metrics := NewMetrics()

	call(&answering{status: http.StatusServiceUnavailable}, metrics, context.Background())

	if body := scrape(metrics); !strings.Contains(body, `operation="analytics",outcome="error"`) {
		t.Fatalf("body\n%s", body)
	}
}

func TestTransportFailureIsAFailedCall(t *testing.T) {
	metrics := NewMetrics()

	call(&answering{}, metrics, context.Background())

	if body := scrape(metrics); !strings.Contains(body, `outcome="error"`) {
		t.Fatalf("body\n%s", body)
	}
}

func TestRejectedRangeIsNotAFailedCall(t *testing.T) {
	metrics := NewMetrics()

	call(&answering{status: http.StatusBadRequest}, metrics, context.Background())

	if body := scrape(metrics); strings.Contains(body, `outcome="error"`) {
		t.Fatalf("body\n%s", body)
	}
}
