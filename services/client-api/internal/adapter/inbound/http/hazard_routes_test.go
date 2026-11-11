package httpapi

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"example.com/akuanaktehat/client-api/internal/application"
	"example.com/akuanaktehat/client-api/internal/authn"
	"example.com/akuanaktehat/client-api/internal/middleware"
)

// scriptedUpstream records what the router asked for and answers as told.
type scriptedUpstream struct {
	query url.Values
	id    string
	page  application.Page
	err   error
}

func (u *scriptedUpstream) List(_ context.Context, query url.Values) (application.Page, error) {
	u.query = query
	return u.page, u.err
}

func (u *scriptedUpstream) Get(_ context.Context, id string) (map[string]any, error) {
	u.id = id
	return map[string]any{"hazard_id": id, "sources": []any{}}, u.err
}

type hazardFixture struct {
	handler  http.Handler
	upstream *scriptedUpstream
	token    string
}

func newHazardFixture(t *testing.T) hazardFixture {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	upstream := &scriptedUpstream{page: application.Page{Data: []map[string]any{}, Sources: []application.Source{}}}
	verifier := authn.Verifier{Key: public, Issuer: "test", Audience: "test"}
	handler := New(application.Service{Upstream: upstream}, verifier, middleware.New(100, 100, middleware.NewAdmission(10, 0)), 100, 500)
	return hazardFixture{handler: handler, upstream: upstream, token: testToken(t, private, "media")}
}

func (f hazardFixture) get(path string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Authorization", "Bearer "+f.token)
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	return recorder
}

func (f hazardFixture) getWithoutToken(path string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func TestHealthAnswersWithoutToken(t *testing.T) {
	f := newHazardFixture(t)

	recorder := f.getWithoutToken("/health")

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestReadyAnswersWhileTheAggregatorIsDown(t *testing.T) {
	f := newHazardFixture(t)
	f.upstream.err = errors.New("aggregator down")

	recorder := f.getWithoutToken("/ready")

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestReadyDoesNotCallTheAggregator(t *testing.T) {
	f := newHazardFixture(t)

	f.getWithoutToken("/ready")

	if f.upstream.query != nil || f.upstream.id != "" {
		t.Fatal("readiness reached the Aggregator")
	}
}

func TestHazardsRejectMissingToken(t *testing.T) {
	f := newHazardFixture(t)

	recorder := f.getWithoutToken("/v1/hazards")

	if recorder.Code != http.StatusUnauthorized || !strings.Contains(recorder.Body.String(), `"invalid_token"`) {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
}

func TestHazardsRejectMalformedToken(t *testing.T) {
	f := newHazardFixture(t)
	f.token = "not-a-jwt"

	recorder := f.get("/v1/hazards")

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestHazardQueriesAreValidatedBeforeTheAggregator(t *testing.T) {
	longCursor := strings.Repeat("c", 2049)
	for _, tc := range []struct{ name, path, code string }{
		{"unknown key", "/v1/hazards?colour=red", "invalid_query"},
		{"repeated key", "/v1/hazards?limit=1&limit=2", "invalid_query"},
		{"broken encoding", "/v1/hazards?since=%zz", "invalid_query"},
		{"include other than raw", "/v1/hazards?include=all", "invalid_include"},
		{"unknown type", "/v1/hazards?type=FLOOD", "invalid_type"},
		{"empty type", "/v1/hazards?type=", "invalid_type"},
		{"empty severity", "/v1/hazards?severity=", "invalid_severity"},
		{"empty since", "/v1/hazards?since=", "invalid_since"},
		{"zero limit", "/v1/hazards?limit=0", "invalid_limit"},
		{"limit above max", "/v1/hazards?limit=501", "invalid_limit"},
		{"text limit", "/v1/hazards?limit=ten", "invalid_limit"},
		{"empty cursor", "/v1/hazards?cursor=", "invalid_cursor"},
		{"long cursor", "/v1/hazards?cursor=" + longCursor, "invalid_cursor"},
		{"list key on detail", "/v1/hazards/hz-1?limit=5", "invalid_query"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHazardFixture(t)

			recorder := f.get(tc.path)

			if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"`+tc.code+`"`) {
				t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
			}
			if f.upstream.query != nil || f.upstream.id != "" {
				t.Fatal("invalid request reached the Aggregator")
			}
		})
	}
}

func TestHazardDetailRejectsNestedPath(t *testing.T) {
	f := newHazardFixture(t)

	recorder := f.get("/v1/hazards/hz-1/extra")

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestHazardDetailRejectsOverlongID(t *testing.T) {
	f := newHazardFixture(t)

	recorder := f.get("/v1/hazards/" + strings.Repeat("x", 129))

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestHazardDetailAsksTheAggregatorForTheID(t *testing.T) {
	f := newHazardFixture(t)

	f.get("/v1/hazards/hz-42")

	if f.upstream.id != "hz-42" {
		t.Fatalf("id %q", f.upstream.id)
	}
}

func TestVolcanicRouteAsksForVolcanicHazards(t *testing.T) {
	f := newHazardFixture(t)

	f.get("/v1/hazards/volcanic")

	if got := f.upstream.query.Get("type"); got != "VOLCANIC" {
		t.Fatalf("type %q", got)
	}
}

func TestListUsesTheDefaultPageSize(t *testing.T) {
	f := newHazardFixture(t)

	f.get("/v1/hazards")

	if got := f.upstream.query.Get("limit"); got != "100" {
		t.Fatalf("limit %q", got)
	}
}

func TestListSendsSinceInUTC(t *testing.T) {
	f := newHazardFixture(t)

	f.get("/v1/hazards?since=" + url.QueryEscape("2026-11-01T07:00:00+07:00"))

	if got := f.upstream.query.Get("since"); got != "2026-11-01T00:00:00Z" {
		t.Fatalf("since %q", got)
	}
}

func TestListDoesNotForwardFieldSelection(t *testing.T) {
	f := newHazardFixture(t)

	f.get("/v1/hazards?fields=hazard_id")

	if f.upstream.query.Has("fields") || f.upstream.query.Has("include") {
		t.Fatalf("query %v", f.upstream.query)
	}
}

func TestListKeepsThePartialMarker(t *testing.T) {
	f := newHazardFixture(t)
	f.upstream.page.Partial = true
	f.upstream.page.UnavailableUnits = []string{"shard-2"}

	recorder := f.get("/v1/hazards")

	body := recorder.Body.String()
	if !strings.Contains(body, `"partial":true`) || !strings.Contains(body, `"unavailable_units":["shard-2"]`) {
		t.Fatalf("body %s", body)
	}
}

func TestAggregatorErrorsMapToStatusCodes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"not found", application.ErrNotFound, http.StatusNotFound, "not_found"},
		{"overloaded", application.ErrOverloaded, http.StatusTooManyRequests, "upstream_overloaded"},
		{"unavailable", errors.New("connection refused"), http.StatusServiceUnavailable, "dependency_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHazardFixture(t)
			f.upstream.err = tc.err

			recorder := f.get("/v1/hazards/hz-1")

			if recorder.Code != tc.status || !strings.Contains(recorder.Body.String(), `"`+tc.code+`"`) {
				t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestOverloadedAggregatorAsksClientToRetry(t *testing.T) {
	f := newHazardFixture(t)
	f.upstream.err = application.ErrOverloaded

	recorder := f.get("/v1/hazards")

	if recorder.Header().Get("Retry-After") != "1" {
		t.Fatalf("headers %v", recorder.Header())
	}
}
