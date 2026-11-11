package httpapi

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/akuanaktehat/client-api/internal/application"
	"example.com/akuanaktehat/client-api/internal/authn"
	"example.com/akuanaktehat/client-api/internal/middleware"
	"github.com/golang-jwt/jwt/v5"
)

type recordingPublisher struct {
	reports []application.FieldReport
	fail    bool
}

func (p *recordingPublisher) Publish(_ context.Context, report application.FieldReport, _ string) error {
	if p.fail {
		return errors.New("no ack")
	}
	p.reports = append(p.reports, report)
	return nil
}

type recordingOps struct{ calls []string }

func (o *recordingOps) Forward(_ context.Context, method, path string, _ io.Reader) (application.Forwarded, error) {
	o.calls = append(o.calls, method+" "+path)
	return application.Forwarded{Status: http.StatusOK, ContentType: "application/json", Headers: http.Header{}, Body: []byte(`{"items":[]}`)}, nil
}

const validReport = `{"report_id":"0199b1c2-8f00-7000-8000-00000000f001","observed_at":"2026-11-01T00:10:00Z","category":"damage",` +
	`"area_name":"Palu","latitude":-0.89,"longitude":119.87,"description":"Jembatan retak"}`

type m2Fixture struct {
	handler   http.Handler
	publisher *recordingPublisher
	ops       *recordingOps
	sign      func(subject, scope string) string
}

func newM2Fixture(t *testing.T) m2Fixture {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	fixture := m2Fixture{publisher: &recordingPublisher{}, ops: &recordingOps{}}
	verifier := authn.Verifier{Key: public, Issuer: "bnpb-auth", Audience: "bnpb-api", Leeway: time.Minute}
	fixture.handler = NewWithExtras(application.Service{Upstream: &upstream{}}, verifier, middleware.New(100, 100, middleware.NewAdmission(10, 0)),
		Paging{Default: 100, Max: 500}, Extras{Reports: fixture.publisher, Ops: fixture.ops})
	fixture.sign = func(subject, scope string) string {
		claims := authn.Claims{Scope: scope, RegisteredClaims: jwt.RegisteredClaims{Issuer: "bnpb-auth", Subject: subject, ID: subject,
			Audience: jwt.ClaimStrings{"bnpb-api"}, IssuedAt: jwt.NewNumericDate(time.Now()), ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute))}}
		token, signErr := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(private)
		if signErr != nil {
			t.Fatal(signErr)
		}
		return token
	}
	return fixture
}

func (f m2Fixture) post(path, token, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	return recorder
}

func TestFieldReportIsAcceptedOnlyAfterPublish(t *testing.T) {
	fixture := newM2Fixture(t)

	recorder := fixture.post("/field-reports", fixture.sign("field-team", "hazard:read:summary field-report:write"), validReport)

	if recorder.Code != http.StatusAccepted || len(fixture.publisher.reports) != 1 || fixture.publisher.reports[0].ClientID != "field-team" {
		t.Fatalf("status %d reports %+v", recorder.Code, fixture.publisher.reports)
	}
}

func TestFieldReportWithoutAckIsNeverAccepted(t *testing.T) {
	fixture := newM2Fixture(t)
	fixture.publisher.fail = true

	recorder := fixture.post("/v1/field-reports", fixture.sign("field-team", "field-report:write"), validReport)

	if recorder.Code != http.StatusServiceUnavailable || recorder.Header().Get("Retry-After") == "" {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestMediaCannotSendFieldReports(t *testing.T) {
	fixture := newM2Fixture(t)

	recorder := fixture.post("/field-reports", fixture.sign("media", "hazard:read:summary"), validReport)

	if recorder.Code != http.StatusForbidden || len(fixture.publisher.reports) != 0 {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestFieldReportRejectsUnknownField(t *testing.T) {
	fixture := newM2Fixture(t)
	body := strings.Replace(validReport, `"category"`, `"extra":1,"category"`, 1)

	recorder := fixture.post("/field-reports", fixture.sign("field-team", "field-report:write"), body)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestOpsRoutesNeedOpsScope(t *testing.T) {
	fixture := newM2Fixture(t)

	denied := fixture.post("/v1/ops/unprocessed/reprocess", fixture.sign("field-team", "field-report:write"), "{}")
	allowed := fixture.post("/v1/ops/unprocessed/reprocess", fixture.sign("bnpb-ops", "ops:failed:write"), "{}")

	if denied.Code != http.StatusForbidden || allowed.Code != http.StatusOK || len(fixture.ops.calls) != 1 {
		t.Fatalf("denied %d allowed %d calls %v", denied.Code, allowed.Code, fixture.ops.calls)
	}
}
