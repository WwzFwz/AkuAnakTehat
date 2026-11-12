package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/akuanaktehat/field-cli/internal/report"
)

// fieldServer fakes the token endpoint plus the routes a test adds.
func fieldServer(t *testing.T, routes map[string]http.HandlerFunc) (*Client, func()) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"access","token_type":"Bearer","expires_in":60,"refresh_token":"refresh"}`))
	})
	for pattern, handler := range routes {
		mux.HandleFunc(pattern, handler)
	}
	server := httptest.NewServer(mux)
	c, err := New(Config{APIURL: server.URL, AuthURL: server.URL, ClientID: "field-team", ClientSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	return c, server.Close
}

func spooledReport(t *testing.T) (*report.Spool, report.Report) {
	t.Helper()
	spool, err := report.OpenSpool(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id, _ := report.NewID()
	r := report.Report{ReportID: id, ObservedAt: "2026-11-14T00:10:00Z", Category: "damage", AreaName: "Palu",
		Latitude: -0.89, Longitude: 119.87, Description: "Jembatan retak."}
	if err := spool.Save(r); err != nil {
		t.Fatal(err)
	}
	return spool, r
}

func TestSendPendingMarksAcceptedReportsAndKeepsTheSameReportID(t *testing.T) {
	var bodies []string
	c, stop := fieldServer(t, map[string]http.HandlerFunc{"POST /field-reports": func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		w.WriteHeader(http.StatusAccepted)
	}})
	defer stop()
	spool, r := spooledReport(t)

	sent, err := c.SendPending(context.Background(), spool)
	pending, _ := spool.Pending()

	if err != nil || sent != 1 || len(pending) != 0 {
		t.Fatalf("sent=%d err=%v pending=%v", sent, err, pending)
	}
	if len(bodies) != 1 || !strings.Contains(bodies[0], r.ReportID) {
		t.Fatalf("bodies=%v", bodies)
	}
}

func TestSendPendingKeepsTheReportWhenKafkaIsUnavailable(t *testing.T) {
	c, stop := fieldServer(t, map[string]http.HandlerFunc{"POST /field-reports": func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"report_not_accepted"}`))
	}})
	defer stop()
	spool, _ := spooledReport(t)

	sent, err := c.SendPending(context.Background(), spool)
	pending, _ := spool.Pending()

	if sent != 0 || !IsRetryable(err) || len(pending) != 1 {
		t.Fatalf("sent=%d err=%v retryable=%v pending=%d", sent, err, IsRetryable(err), len(pending))
	}
}

func TestIsRetryableSeparatesBadInputFromTemporaryFailures(t *testing.T) {
	cases := map[error]bool{
		&APIError{Status: http.StatusServiceUnavailable}: true,
		&APIError{Status: http.StatusTooManyRequests}:    true,
		&APIError{Status: http.StatusBadRequest}:         false,
		fmt.Errorf("x: %w", report.ErrInvalidReport):     false,
		errors.New("connection refused"):                 true,
	}
	for err, want := range cases {
		if got := IsRetryable(err); got != want {
			t.Fatalf("%v: got %v want %v", err, got, want)
		}
	}
}

// alertServer streams the given SSE bodies, one per connection, and records receipts.
type alertServer struct {
	mu       sync.Mutex
	streams  []string
	opened   int
	receipts []string
}

func (s *alertServer) routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /v1/alerts/stream": func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			body := ""
			if s.opened < len(s.streams) {
				body = s.streams[s.opened]
			}
			s.opened++
			s.mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, body)
		},
		"POST /v1/alerts/{id}/receipt": func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			s.receipts = append(s.receipts, r.PathValue("id")+"@"+r.Header.Get("X-Device-ID"))
			s.mu.Unlock()
			_, _ = fmt.Fprintf(w, `{"alert_id":%s,"device_id":%q,"first_receipt":true}`, r.PathValue("id"), r.Header.Get("X-Device-ID"))
		},
	}
}

func event(id int, path string) string {
	return fmt.Sprintf("id: %d\nevent: alert\ndata: {\"alert_id\":%d,\"severity\":\"AWAS\",\"path\":%q}\n\n", id, id, path)
}

func TestStreamShowsEachAlertOnceAndConfirmsEveryDelivery(t *testing.T) {
	fake := &alertServer{streams: []string{": ping\n\n" + event(7, "critical") + event(7, "critical"), event(7, "critical") + event(8, "regular")}}
	c, stop := fieldServer(t, fake.routes())
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var shown []int64
	cfg := StreamConfig{DeviceID: "cli-1", MaxBackoff: 10 * time.Millisecond, OnAlert: func(a Alert) error {
		shown = append(shown, a.AlertID)
		if a.AlertID == 8 {
			cancel()
		}
		return nil
	}}

	err := c.StreamAlerts(ctx, cfg)

	if !errors.Is(err, context.Canceled) || len(shown) != 2 || shown[0] != 7 || shown[1] != 8 {
		t.Fatalf("err=%v shown=%v", err, shown)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.opened != 2 || len(fake.receipts) < 3 || fake.receipts[0] != "7@cli-1" {
		t.Fatalf("opened=%d receipts=%v", fake.opened, fake.receipts)
	}
}

func TestStreamStopsWhenTheTokenLacksTheAlertScope(t *testing.T) {
	c, stop := fieldServer(t, map[string]http.HandlerFunc{"GET /v1/alerts/stream": func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"scope alert:read wajib"}}`))
	}})
	defer stop()

	err := c.StreamAlerts(context.Background(), StreamConfig{DeviceID: "cli-1", OnAlert: func(Alert) error { return nil }})

	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusForbidden || apiErr.Code != "forbidden" {
		t.Fatalf("err=%v", err)
	}
}

func TestStreamRejectsAnInvalidDeviceID(t *testing.T) {
	c, stop := fieldServer(t, nil)
	defer stop()

	err := c.StreamAlerts(context.Background(), StreamConfig{DeviceID: "bad id!", OnAlert: func(Alert) error { return nil }})

	if !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("err=%v", err)
	}
}
