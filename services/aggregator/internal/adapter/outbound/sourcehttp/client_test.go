package sourcehttp

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDeadlineCredentialsAndServerTime(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-BMKG-Key") != "test-key" || r.Header.Get("X-Correlation-ID") != "test-correlation" {
			t.Error("credential or correlation header missing")
		}
		if r.URL.Query().Get("since") != "2026-09-01T00:00:00Z" {
			t.Error("since not encoded")
		}
		if r.URL.Path == "/hang" {
			<-r.Context().Done()
			return
		}
		w.Header().Set("Date", "Sat, 14 Nov 2026 00:00:30 GMT")
		_, _ = w.Write([]byte("[]"))
	}))
	defer server.Close()
	client := New(Config{Name: "bmkg", BaseURL: server.URL, Header: "X-BMKG-Key", Credential: "test-key", Timeout: 50 * time.Millisecond})
	defer client.Close()
	since := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

	_, hangErr := client.Endpoint("/hang")(context.Background(), since, "test-correlation")
	response, err := client.Endpoint("/ok")(context.Background(), since, "test-correlation")

	if hangErr == nil || err != nil {
		t.Fatalf("hang %v ok %v", hangErr, err)
	}
	if !response.ServerTime.Equal(time.Date(2026, 11, 14, 0, 0, 30, 0, time.UTC)) {
		t.Fatalf("server time %v", response.ServerTime)
	}
}

func TestOversizedBodyIsTruncatedWithHash(t *testing.T) {
	big := bytes.Repeat([]byte("x"), ForwardLimit+10)

	response, err := readBody(bytes.NewReader(big))

	if err != nil || !response.Truncation.Truncated || response.Truncation.Size != int64(len(big)) {
		t.Fatalf("err %v truncation %+v", err, response.Truncation)
	}
	if len(response.Body) != truncatedPrefix || len(response.Truncation.SHA256) != 64 {
		t.Fatalf("body %d hash %q", len(response.Body), response.Truncation.SHA256)
	}
}
