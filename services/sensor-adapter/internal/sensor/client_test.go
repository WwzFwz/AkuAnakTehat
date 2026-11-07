package sensor

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"example.com/akuanaktehat/sensor-adapter/internal/poller"
)

func newClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &Client{BaseURL: server.URL, Token: "t0ken", HTTP: server.Client(), Timeout: 200 * time.Millisecond,
		Observe: func(string, time.Time, error) {}}
}

func TestObservationsSendsTokenCursorAndLimit(t *testing.T) {
	var auth, query string
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		auth, query = r.Header.Get("Authorization"), r.URL.RawQuery
		_, _ = io.WriteString(w, `{"items":[]}`)
	})

	body, err := client.Observations(context.Background(), "abc", 50)

	if err != nil || string(body) != `{"items":[]}` || auth != "Bearer t0ken" || query != "cursor=abc&limit=50" {
		t.Fatalf("body %s auth %q query %q err %v", body, auth, query, err)
	}
}

func TestRateLimitCarriesRetryAfter(t *testing.T) {
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
	})

	_, err := client.Observations(context.Background(), "", 10)

	var limited *poller.RetryAfterError
	if !errors.As(err, &limited) || limited.Wait != 7*time.Second {
		t.Fatalf("err %v", err)
	}
}

func TestStatusMapsToNamedFailure(t *testing.T) {
	cases := map[int]error{401: poller.ErrUnauthorized, 400: poller.ErrRejected, 503: poller.ErrUnavailable}
	for status, want := range cases {
		client := newClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })

		_, err := client.Observations(context.Background(), "", 10)

		if !errors.Is(err, want) {
			t.Fatalf("status %d err %v", status, err)
		}
	}
}

func TestHangingSensorTimesOut(t *testing.T) {
	release := make(chan struct{})
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)

	_, err := client.Observations(context.Background(), "", 10)

	if !errors.Is(err, poller.ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
}

func TestBodyCutShortIsReportedWithItsBytes(t *testing.T) {
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, `{"items":[{"obs`)
	})

	body, err := client.Observations(context.Background(), "", 10)

	if !errors.Is(err, poller.ErrTruncated) || string(body) != `{"items":[{"obs` {
		t.Fatalf("body %q err %v", body, err)
	}
}

func TestRetryAfterAcceptsHTTPDate(t *testing.T) {
	wait := retryAfter(time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))

	if wait < 59*time.Minute {
		t.Fatalf("wait %v", wait)
	}
}
