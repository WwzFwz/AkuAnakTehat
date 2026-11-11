package aggregator

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

const sample = `{"from":null,"to":null,"bucket":"day","generated_at":"2026-11-14T00:00:00Z","total":160,
"totals":{"SEISMIC":120,"TSUNAMI":3,"VOLCANIC":10,"WILDFIRE":28,"COASTAL":2},
"series":[{"hazard_type":"SEISMIC","points":[{"start":"2026-11-13T00:00:00Z","count":41}]}],
"by_severity":[{"hazard_type":"SEISMIC","severity":"WASPADA","count":30}],
"by_area":[{"area_name":"Selatan Jawa","hazard_type":"SEISMIC","count":12}],
"partial":true,"unavailable_units":["shard-2"]}`

// aggregatorStub answers every request with status and body, and remembers the request.
type aggregatorStub struct {
	status int
	body   string
	seen   *http.Request
}

func (s *aggregatorStub) start(t *testing.T) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.seen = r
		w.WriteHeader(s.status)
		_, _ = w.Write([]byte(s.body))
	}))
	t.Cleanup(server.Close)
	return New(server.URL+"/", "analytics-key", &http.Client{Timeout: time.Second})
}

func at(stamp string) *time.Time {
	parsed, _ := time.Parse(time.RFC3339, stamp)
	return &parsed
}

func TestSummarySendsTheAnalyticsKey(t *testing.T) {
	stub := &aggregatorStub{status: http.StatusOK, body: sample}

	_, _ = stub.start(t).Summary(context.Background(), Period{})

	if stub.seen.Header.Get("X-Internal-Key") != "analytics-key" || stub.seen.URL.Path != "/internal/analytics/summary" {
		t.Fatalf("path %q headers %v", stub.seen.URL.Path, stub.seen.Header)
	}
}

func TestSummarySendsThePeriod(t *testing.T) {
	stub := &aggregatorStub{status: http.StatusOK, body: sample}
	period := Period{From: at("2026-11-07T00:00:00+07:00"), To: at("2026-11-14T00:00:00Z"), Bucket: "hour"}

	_, _ = stub.start(t).Summary(context.Background(), period)

	want := url.Values{"from": {"2026-11-06T17:00:00Z"}, "to": {"2026-11-14T00:00:00Z"}, "bucket": {"hour"}}
	if got := stub.seen.URL.Query(); got.Encode() != want.Encode() {
		t.Fatalf("query %v", got)
	}
}

func TestSummaryWithoutPeriodSendsNoQuery(t *testing.T) {
	stub := &aggregatorStub{status: http.StatusOK, body: sample}

	_, _ = stub.start(t).Summary(context.Background(), Period{})

	if stub.seen.URL.RawQuery != "" {
		t.Fatalf("query %q", stub.seen.URL.RawQuery)
	}
}

func TestSummaryKeepsTheNumbersAndThePartialMarker(t *testing.T) {
	stub := &aggregatorStub{status: http.StatusOK, body: sample}

	summary, err := stub.start(t).Summary(context.Background(), Period{})

	if err != nil || summary.Total != 160 || summary.Totals["TSUNAMI"] != 3 || summary.Series[0].Points[0].Count != 41 {
		t.Fatalf("summary %+v err %v", summary, err)
	}
	if !summary.Partial || len(summary.UnavailableUnits) != 1 || summary.UnavailableUnits[0] != "shard-2" {
		t.Fatalf("partial %v units %v", summary.Partial, summary.UnavailableUnits)
	}
}

func TestRejectedRangeIsAnInvalidPeriod(t *testing.T) {
	stub := &aggregatorStub{status: http.StatusBadRequest, body: `{"error":"invalid_range"}`}

	_, err := stub.start(t).Summary(context.Background(), Period{})

	if !errors.Is(err, ErrInvalidPeriod) {
		t.Fatalf("err %v", err)
	}
}

func TestUnreachableShardsMakeTheSummaryUnavailable(t *testing.T) {
	stub := &aggregatorStub{status: http.StatusServiceUnavailable, body: `{"error":"dependency_unavailable"}`}

	_, err := stub.start(t).Summary(context.Background(), Period{})

	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
}

func TestWrongKeyMakesTheSummaryUnavailable(t *testing.T) {
	stub := &aggregatorStub{status: http.StatusUnauthorized, body: `{"error":"invalid_credentials"}`}

	_, err := stub.start(t).Summary(context.Background(), Period{})

	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
}

func TestMalformedAnswerMakesTheSummaryUnavailable(t *testing.T) {
	stub := &aggregatorStub{status: http.StatusOK, body: `{"total":`}

	_, err := stub.start(t).Summary(context.Background(), Period{})

	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
}

func TestAnswerWithoutTotalsIsUnavailable(t *testing.T) {
	stub := &aggregatorStub{status: http.StatusOK, body: `{"total":0}`}

	_, err := stub.start(t).Summary(context.Background(), Period{})

	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
}

func TestDownAggregatorIsUnavailable(t *testing.T) {
	client := New("http://127.0.0.1:1", "key", &http.Client{Timeout: time.Second})

	_, err := client.Summary(context.Background(), Period{})

	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
}
