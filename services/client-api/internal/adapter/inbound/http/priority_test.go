package httpapi

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"example.com/akuanaktehat/client-api/internal/application"
	"example.com/akuanaktehat/client-api/internal/authn"
	"example.com/akuanaktehat/client-api/internal/middleware"
)

// firstCallBlocks holds the first list request until released and answers the rest
// at once, so one request can keep a slot busy while others are tried.
type firstCallBlocks struct {
	once    sync.Once
	started chan struct{}
	release chan struct{}
}

func (u *firstCallBlocks) List(ctx context.Context, _ url.Values) (application.Page, error) {
	first := false
	u.once.Do(func() { first = true })
	if first {
		close(u.started)
		select {
		case <-u.release:
		case <-ctx.Done():
		}
	}
	return application.Page{Data: []map[string]any{}, Sources: []application.Source{}}, nil
}

func (u *firstCallBlocks) Get(context.Context, string) (map[string]any, error) {
	return map[string]any{"hazard_id": "demo"}, nil
}

type priorityFixture struct {
	handler  http.Handler
	upstream *firstCallBlocks
	private  ed25519.PrivateKey
}

// newPriorityFixture serves two requests at once, one slot of which is reserved.
func newPriorityFixture(t *testing.T) priorityFixture {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	upstream := &firstCallBlocks{started: make(chan struct{}), release: make(chan struct{})}
	limits := middleware.New(100, 100, middleware.NewAdmission(2, 1))
	handler := New(application.Service{Upstream: upstream}, authn.Verifier{Key: public, Issuer: "test", Audience: "test"},
		limits, 100, 500)
	return priorityFixture{handler: handler, upstream: upstream, private: private}
}

func (f priorityFixture) list(t *testing.T, subject string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/v1/hazards", nil)
	request.Header.Set("Authorization", "Bearer "+testToken(t, f.private, subject))
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	return recorder
}

// occupyWithMedia keeps one Media request in flight until the test ends.
func (f priorityFixture) occupyWithMedia(t *testing.T) {
	done := make(chan struct{})
	go func() {
		f.list(t, "media")
		close(done)
	}()
	<-f.upstream.started
	t.Cleanup(func() {
		close(f.upstream.release)
		<-done
	})
}

func TestMediaIsRejectedFirstUnderLoad(t *testing.T) {
	f := newPriorityFixture(t)
	f.occupyWithMedia(t)

	recorder := f.list(t, "media")

	if recorder.Code != http.StatusTooManyRequests || !strings.Contains(recorder.Body.String(), `"upstream_overloaded"`) {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Retry-After") != "1" {
		t.Fatalf("headers %v", recorder.Header())
	}
}

func TestFieldTeamIsServedWhileMediaIsRejected(t *testing.T) {
	f := newPriorityFixture(t)
	f.occupyWithMedia(t)

	recorder := f.list(t, "field-team")

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
}

func TestOpsIsServedWhileMediaIsRejected(t *testing.T) {
	f := newPriorityFixture(t)
	f.occupyWithMedia(t)

	recorder := f.list(t, "bnpb-ops")

	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
}
