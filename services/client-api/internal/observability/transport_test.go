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

func call(t *testing.T, base *answering, metrics *Metrics, ctx context.Context) {
	t.Helper()
	transport := Transport{Base: base, Metrics: metrics, Dependency: "aggregator"}
	request := httptest.NewRequest(http.MethodGet, "http://aggregator:9000/internal/hazards?limit=5", nil).WithContext(ctx)
	if resp, err := transport.RoundTrip(request); err == nil {
		resp.Body.Close()
	}
}

func scrapeMetrics(metrics *Metrics) string {
	recorder := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return recorder.Body.String()
}

func tracedContext(t *testing.T) context.Context {
	t.Helper()
	traceID, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	spanID, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	parent := trace.SpanContextConfig{TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled}
	return trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(parent))
}

func TestCallToAggregatorCarriesTheTrace(t *testing.T) {
	base := &answering{status: http.StatusOK}

	call(t, base, NewMetrics(), tracedContext(t))

	if got := base.seen.Header.Get("traceparent"); !strings.Contains(got, "4bf92f3577b34da6a3ce929d0e0e4736") {
		t.Fatalf("traceparent %q", got)
	}
}

func TestSuccessfulCallIsCountedPerOperation(t *testing.T) {
	metrics := NewMetrics()

	call(t, &answering{status: http.StatusOK}, metrics, context.Background())

	want := `bnpb_outbound_requests_total{dependency="aggregator",operation="hazards",outcome="ok",service="client-api"} 1`
	if body := scrapeMetrics(metrics); !strings.Contains(body, want) {
		t.Fatalf("missing %s in\n%s", want, body)
	}
}

func TestServerErrorIsCountedAsFailedCall(t *testing.T) {
	metrics := NewMetrics()

	call(t, &answering{status: http.StatusServiceUnavailable}, metrics, context.Background())

	if body := scrapeMetrics(metrics); !strings.Contains(body, `operation="hazards",outcome="error"`) {
		t.Fatalf("body\n%s", body)
	}
}

func TestTransportFailureIsCountedAsFailedCall(t *testing.T) {
	metrics := NewMetrics()

	call(t, &answering{}, metrics, context.Background())

	if body := scrapeMetrics(metrics); !strings.Contains(body, `operation="hazards",outcome="error"`) {
		t.Fatalf("body\n%s", body)
	}
}

func TestClientErrorIsNotAFailedCall(t *testing.T) {
	metrics := NewMetrics()

	call(t, &answering{status: http.StatusNotFound}, metrics, context.Background())

	if body := scrapeMetrics(metrics); strings.Contains(body, `outcome="error"`) {
		t.Fatalf("body\n%s", body)
	}
}

func TestOpsRoutesAreOneOperation(t *testing.T) {
	operation := operationOf("/internal/unprocessed/msg-1/payload")

	if operation != "unprocessed" {
		t.Fatalf("operation %q", operation)
	}
}
