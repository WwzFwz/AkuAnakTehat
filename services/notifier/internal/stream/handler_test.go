package stream

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/akuanaktehat/notifier/internal/alerts"
	"example.com/akuanaktehat/notifier/internal/authn"
	"example.com/akuanaktehat/notifier/internal/dedup"
)

type fakeVerifier map[string]string

func (f fakeVerifier) Verify(raw string) (authn.Claims, error) {
	scope, ok := f[raw]
	if !ok {
		return authn.Claims{}, errors.New("bad token")
	}
	claims := authn.Claims{Scope: scope}
	claims.Subject = "field-team"
	return claims, nil
}

type deliveries struct{ count int }

func (d *deliveries) RecordDelivery(string, time.Duration) { d.count++ }

func newServer(t *testing.T) (*httptest.Server, *alerts.Raiser, *deliveries) {
	t.Helper()
	return newServerWith(t, 50*time.Millisecond)
}

func newServerWith(t *testing.T, resend time.Duration) (*httptest.Server, *alerts.Raiser, *deliveries) {
	t.Helper()
	db, err := dedup.Open(context.Background(), filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	store, _ := alerts.Open(context.Background(), db.DB)
	hub := alerts.NewHub()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	recorder := &deliveries{}
	mux := http.NewServeMux()
	Register(mux, Deps{Verifier: fakeVerifier{"good": "hazard:read:raw alert:read", "media": "hazard:read:summary"},
		Store: store, Hub: hub, Window: time.Hour, Resend: resend, Heartbeat: time.Second, RegularBatch: 2,
		Recorder: recorder, Logger: logger, Now: time.Now})
	server := httptest.NewServer(mux)
	t.Cleanup(func() { server.Close(); db.Close() })
	return server, &alerts.Raiser{Store: store, Hub: hub, Logger: logger, Now: time.Now}, recorder
}

func request(t *testing.T, method, url, token string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, url, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Device-ID", "dev-1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func raise(t *testing.T, raiser *alerts.Raiser, hazard string) {
	t.Helper()
	raiseOn(t, raiser, hazard, alerts.PathCritical)
}

func raiseOn(t *testing.T, raiser *alerts.Raiser, hazard, path string) {
	t.Helper()
	a := alerts.Alert{HazardID: hazard, Severity: "AWAS", Path: path, ReceivedAt: time.Now(), Hazard: []byte(`{"x":1}`)}
	if _, err := raiser.Raise(context.Background(), a, "c"); err != nil {
		t.Fatal(err)
	}
}

// nextID reads the stream until it sees an event id.
func nextID(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if id, ok := strings.CutPrefix(strings.TrimSpace(line), "id: "); ok {
			return id
		}
	}
}

func TestStreamRejectsTokenWithoutAlertScope(t *testing.T) {
	server, _, _ := newServer(t)

	resp := request(t, http.MethodGet, server.URL+"/v1/alerts/stream", "media")

	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestStreamRejectsInvalidToken(t *testing.T) {
	server, _, _ := newServer(t)

	resp := request(t, http.MethodGet, server.URL+"/v1/alerts/stream", "forged")

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestStreamDeliversAlertRaisedBeforeConnecting(t *testing.T) {
	server, raiser, _ := newServer(t)
	raise(t, raiser, "h1")

	resp := request(t, http.MethodGet, server.URL+"/v1/alerts/stream", "good")
	defer resp.Body.Close()

	if id := nextID(t, bufio.NewReader(resp.Body)); id != "1" {
		t.Fatalf("id %s", id)
	}
}

func TestStreamResendsUntilReceipt(t *testing.T) {
	server, raiser, recorder := newServer(t)
	raise(t, raiser, "h1")
	resp := request(t, http.MethodGet, server.URL+"/v1/alerts/stream", "good")
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	first, again := nextID(t, reader), nextID(t, reader)

	receipt := request(t, http.MethodPost, server.URL+"/v1/alerts/1/receipt", "good")

	if first != "1" || again != "1" || receipt.StatusCode != http.StatusOK || recorder.count != 1 {
		t.Fatalf("first %s again %s receipt %d deliveries %d", first, again, receipt.StatusCode, recorder.count)
	}
}

func TestStreamPushesNewAlertImmediately(t *testing.T) {
	server, raiser, _ := newServer(t)
	resp := request(t, http.MethodGet, server.URL+"/v1/alerts/stream", "good")
	defer resp.Body.Close()
	time.Sleep(20 * time.Millisecond)

	raise(t, raiser, "h9")

	if id := nextID(t, bufio.NewReader(resp.Body)); id != "1" {
		t.Fatalf("id %s", id)
	}
}

func TestReceiptForMissingAlertIsNotFound(t *testing.T) {
	server, _, _ := newServer(t)

	resp := request(t, http.MethodPost, server.URL+"/v1/alerts/42/receipt", "good")

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

// readIDs collects event ids until the stream is quiet for the given time.
func readIDs(t *testing.T, body io.Reader, quiet time.Duration) []string {
	t.Helper()
	lines := make(chan string, 64)
	go func() {
		scanner := bufio.NewScanner(body)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	var ids []string
	for {
		select {
		case line, open := <-lines:
			if !open {
				return ids
			}
			if id, ok := strings.CutPrefix(line, "id: "); ok {
				ids = append(ids, id)
			}
		case <-time.After(quiet):
			return ids
		}
	}
}

func TestRegularBacklogIsCappedAndCriticalGoesFirst(t *testing.T) {
	server, raiser, _ := newServerWith(t, time.Hour)
	for i := 0; i < 5; i++ {
		raiseOn(t, raiser, fmt.Sprintf("r%d", i), alerts.PathRegular)
	}
	raise(t, raiser, "c1")

	resp := request(t, http.MethodGet, server.URL+"/v1/alerts/stream", "good")
	defer resp.Body.Close()
	ids := readIDs(t, resp.Body, 300*time.Millisecond)

	if len(ids) != 3 || ids[0] != "6" {
		t.Fatalf("ids %v", ids)
	}
}

func TestNewRegularAlertIsNotPushedImmediately(t *testing.T) {
	server, raiser, _ := newServerWith(t, time.Hour)
	resp := request(t, http.MethodGet, server.URL+"/v1/alerts/stream", "good")
	defer resp.Body.Close()
	time.Sleep(50 * time.Millisecond)

	raiseOn(t, raiser, "r1", alerts.PathRegular)

	if ids := readIDs(t, resp.Body, 300*time.Millisecond); len(ids) != 0 {
		t.Fatalf("ids %v", ids)
	}
}
