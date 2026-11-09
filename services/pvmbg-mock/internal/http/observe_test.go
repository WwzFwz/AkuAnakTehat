package httpapi

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func scrape(f fixture) string {
	return f.serve(httptest.NewRequest(http.MethodGet, "/metrics", nil)).Body.String()
}

func TestMetricsCountRequestsUnderTheRoutePattern(t *testing.T) {
	f := newFixture(true)
	f.serve(httptest.NewRequest(http.MethodGet, "/volcanic-reports?since=2026-11-01T00:00:00Z", nil))

	body := scrape(f)

	want := `bnpb_http_requests_total{code="401",method="GET",route="/volcanic-reports",service="pvmbg-mock"} 1`
	if !strings.Contains(body, want) {
		t.Fatalf("missing %s in\n%s", want, body)
	}
}

func TestMetricsLabelUnknownPathsAsUnmatched(t *testing.T) {
	f := newFixture(true)
	f.serve(httptest.NewRequest(http.MethodGet, "/scan/12345", nil))

	body := scrape(f)

	if !strings.Contains(body, `route="unmatched"`) || strings.Contains(body, "/scan/12345") {
		t.Fatalf("body\n%s", body)
	}
}

func TestMetricsRecordRequestDuration(t *testing.T) {
	f := newFixture(true)
	f.serve(httptest.NewRequest(http.MethodGet, "/health", nil))

	body := scrape(f)

	want := `bnpb_http_request_duration_seconds_count{method="GET",route="/health",service="pvmbg-mock"} 1`
	if !strings.Contains(body, want) {
		t.Fatalf("missing %s in\n%s", want, body)
	}
}

func TestRequestLogCarriesTheIncomingTraceID(t *testing.T) {
	var logs bytes.Buffer
	f := newLoggedFixture(true, &logs)
	r := httptest.NewRequest(http.MethodGet, "/health", nil)
	r.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")

	f.serve(r)

	if !strings.Contains(logs.String(), `"trace_id":"4bf92f3577b34da6a3ce929d0e0e4736"`) {
		t.Fatalf("logs %s", logs.String())
	}
}
