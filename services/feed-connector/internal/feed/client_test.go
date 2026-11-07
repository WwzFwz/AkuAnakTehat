package feed

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newClient(handler http.HandlerFunc) (*Client, func()) {
	server := httptest.NewServer(handler)
	return &Client{BaseURL: server.URL, Token: "t0ken", HTTP: server.Client()}, server.Close
}

func TestOpenFromZeroUsesQueryParameter(t *testing.T) {
	var query, lastID string
	client, done := newClient(func(w http.ResponseWriter, r *http.Request) {
		query, lastID = r.URL.RawQuery, r.Header.Get("Last-Event-ID")
	})
	defer done()

	body, err := client.Open(context.Background(), 0)

	if err != nil || query != "from=0" || lastID != "" {
		t.Fatalf("query %q last %q err %v", query, lastID, err)
	}
	body.Close()
}

func TestOpenResumesWithLastEventID(t *testing.T) {
	var lastID string
	client, done := newClient(func(w http.ResponseWriter, r *http.Request) { lastID = r.Header.Get("Last-Event-ID") })
	defer done()

	body, _ := client.Open(context.Background(), 42)

	if lastID != "41" {
		t.Fatalf("Last-Event-ID %q", lastID)
	}
	body.Close()
}

func TestOpenSendsBearerToken(t *testing.T) {
	var auth string
	client, done := newClient(func(w http.ResponseWriter, r *http.Request) { auth = r.Header.Get("Authorization") })
	defer done()

	body, _ := client.Open(context.Background(), 0)

	if auth != "Bearer t0ken" {
		t.Fatalf("authorization %q", auth)
	}
	body.Close()
}

func TestOpenMapsStatusToNamedError(t *testing.T) {
	cases := map[int]error{401: ErrUnauthorized, 429: ErrTooManyConnections, 400: ErrBadRequest, 503: ErrUnavailable}
	for status, want := range cases {
		client, done := newClient(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"code":"x","message":"y"}}`)
		})

		_, err := client.Open(context.Background(), 0)

		done()
		if !errors.Is(err, want) {
			t.Fatalf("status %d err %v", status, err)
		}
	}
}

func TestReadSessionDecodesLatestOffset(t *testing.T) {
	client, done := newClient(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"profile":"practice","speed":60,"latest_offset":99,"virtual_now":"2026-11-14T00:00:00Z"}`)
	})
	defer done()

	session, err := client.ReadSession(context.Background())

	if err != nil || session.LatestOffset != 99 || session.Speed != 60 {
		t.Fatalf("session %+v err %v", session, err)
	}
}
