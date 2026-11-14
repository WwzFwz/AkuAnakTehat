package aggregator

import (
	"context"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/client-api/internal/application"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestClassifyUpstreamErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{name: "type", status: http.StatusBadRequest, body: `{"error":"invalid_type"}`, want: application.ErrInvalidType},
		{name: "severity", status: http.StatusBadRequest, body: `{"error":"invalid_severity"}`, want: application.ErrInvalidSeverity},
		{name: "since", status: http.StatusBadRequest, body: `{"error":"invalid_since"}`, want: application.ErrInvalidSince},
		{name: "limit", status: http.StatusBadRequest, body: `{"error":"invalid_limit"}`, want: application.ErrInvalidLimit},
		{name: "cursor", status: http.StatusBadRequest, body: `{"error":"invalid_cursor"}`, want: application.ErrInvalidCursor},
		{name: "not found", status: http.StatusNotFound, body: `{"error":"not_found"}`, want: application.ErrNotFound},
		{name: "overloaded", status: http.StatusTooManyRequests, body: `{"error":"upstream_overloaded"}`, want: application.ErrOverloaded},
		{name: "unavailable", status: http.StatusBadGateway, body: `{"error":"dependency_unavailable"}`, want: application.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyUpstream(tc.status, []byte(tc.body)); !errors.Is(got, tc.want) {
				t.Fatalf("error=%v; want %v", got, tc.want)
			}
		})
	}
}

func TestClientListValidatesResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Key") != "internal-secret" {
			t.Error("internal key was not forwarded")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":[],"next_cursor":"next","sources":[]}`))
	}))
	defer server.Close()

	client := New(server.URL, "internal-secret", time.Second)
	page, err := client.List(context.Background(), mapValues("type", "SEISMIC"))
	if err != nil {
		t.Fatal(err)
	}
	if page.NextCursor != "next" || page.Data == nil || page.Sources == nil {
		t.Fatalf("unexpected page: %+v", page)
	}
}

// A first attempt that hangs, like a request to an Aggregator pod that is shutting
// down, must leave the retry enough of the deadline to reach a healthy pod.
func TestRetryGetsTimeAfterAHangingFirstAttempt(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(`{"data":[],"sources":[]}`))
	}))
	defer server.Close()

	_, err := New(server.URL, "key", 500*time.Millisecond).List(context.Background(), mapValues("limit", "1"))

	if err != nil || calls != 2 {
		t.Fatalf("err=%v calls=%d; want a successful retry", err, calls)
	}
}

// A reprocess answers only after every message is handled, which takes longer than
// the query deadline; its own context, not the query transport, must bound it.
func TestOpsForwardWaitsPastTheQueryDeadline(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(`{"selected":1,"recovered":1}`))
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	answer, err := New(server.URL, "key", 100*time.Millisecond).Forward(ctx, http.MethodPost, "/internal/unprocessed/reprocess", nil)

	if err != nil || answer.Status != http.StatusOK {
		t.Fatalf("answer=%+v err=%v; want the slow reprocess answer", answer, err)
	}
}

func TestAttemptsReportOverloadAndHealth(t *testing.T) {
	answers := []int{http.StatusServiceUnavailable, http.StatusOK}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(answers[0])
		answers = answers[1:]
		_, _ = w.Write([]byte(`{"data":[],"sources":[]}`))
	}))
	defer server.Close()
	client := New(server.URL, "key", time.Second)
	var seen []bool
	client.Observe = func(overloaded bool) { seen = append(seen, overloaded) }

	_, _ = client.List(context.Background(), mapValues("limit", "1"))
	_, _ = client.List(context.Background(), mapValues("limit", "1"))

	if len(seen) != 2 || !seen[0] || seen[1] {
		t.Fatalf("observed %v; want overload then health", seen)
	}
}

func mapValues(key, value string) url.Values {
	return url.Values{key: []string{value}}
}

func TestRawNumbersSurviveAndTrailingJSONFails(t *testing.T) {
	for _, suffix := range []string{"", " {}"} {
		t.Run(suffix, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte(`{"hazard_id":"test","attributes":{"large":9007199254740993}}` + suffix))
			}))
			defer server.Close()
			h, err := New(server.URL, "key", time.Second).Get(context.Background(), "test")
			if suffix != "" {
				if err == nil {
					t.Fatal("trailing JSON accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			n := h["attributes"].(map[string]any)["large"]
			if n != json.Number("9007199254740993") {
				t.Fatal("raw number rounded", n)
			}
		})
	}
}
