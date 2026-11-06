package httpapi

import (
	"context"
	"encoding/json"
	"example.com/akuanaktehat/aggregator/internal/application/analytics"
	"example.com/akuanaktehat/aggregator/internal/application/audit"
	"example.com/akuanaktehat/aggregator/internal/application/query"
	"example.com/akuanaktehat/aggregator/internal/application/unprocessed"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeHazards struct {
	filter query.HazardFilter
	getErr error
}

func (f *fakeHazards) List(_ context.Context, filter query.HazardFilter) (query.HazardPage, error) {
	f.filter = filter
	return query.HazardPage{Data: []hazard.Event{{ID: "00000000-0000-0000-0000-000000000001"}}, Partial: true, UnavailableUnits: []string{"shard-2"}}, nil
}

func (f *fakeHazards) Get(context.Context, string) (query.HazardDetail, error) {
	return query.HazardDetail{}, f.getErr
}

type fakeAudit struct{ block chan struct{} }

func (f fakeAudit) Events(context.Context, audit.EventFilter) (audit.EventPage, error) {
	if f.block != nil {
		<-f.block
	}
	return audit.EventPage{Items: []hazard.Event{}, Completeness: audit.Completeness{UnavailableUnits: []string{}}}, nil
}
func (fakeAudit) Checksum(context.Context, string) (audit.ChecksumReport, error) {
	return audit.ChecksumReport{}, audit.ErrBadRequest
}
func (fakeAudit) Location(context.Context, string) (audit.LocationReport, error) {
	return audit.LocationReport{}, audit.ErrNotFound
}

type fakeOps struct{}

func (fakeOps) List(context.Context, unprocessed.Filter) (unprocessed.Page, error) {
	return unprocessed.Page{UnavailableUnits: []string{}}, nil
}
func (fakeOps) Payload(context.Context, string) (unprocessed.Row, error) {
	return unprocessed.Row{}, nil
}
func (fakeOps) Reprocess(context.Context, string, int) (unprocessed.Report, error) {
	return unprocessed.Report{}, nil
}

type fakeAnalytics struct{}

func (fakeAnalytics) Summarize(context.Context, analytics.Period) (analytics.Summary, error) {
	return analytics.Summary{}, nil
}

func newTestHandler(hazards *fakeHazards, auditReader fakeAudit) http.Handler {
	return New(Config{Hazards: hazards, Audit: auditReader, Ops: fakeOps{}, Analytics: fakeAnalytics{},
		Keys: Keys{Internal: "internal-secret", Analytics: "analytics-secret", Audit: "audit-secret"}, Timeout: time.Second})
}

func serve(handler http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, nil)
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestListPassesPartialMarkersAndCorrelation(t *testing.T) {
	hazards := &fakeHazards{}
	headers := map[string]string{"X-Internal-Key": "internal-secret", "X-Correlation-ID": "query-test"}

	recorder := serve(newTestHandler(hazards, fakeAudit{}), http.MethodGet, "/internal/hazards?type=WILDFIRE&limit=2", headers)

	var page query.HazardPage
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil || recorder.Code != http.StatusOK {
		t.Fatalf("status %d err %v", recorder.Code, err)
	}
	if !page.Partial || page.UnavailableUnits[0] != "shard-2" || recorder.Header().Get("X-Correlation-ID") != "query-test" {
		t.Fatalf("page %+v headers %v", page, recorder.Header())
	}
	if hazards.filter.Type != "WILDFIRE" || hazards.filter.Limit != 2 {
		t.Fatalf("filter %+v", hazards.filter)
	}
}

func TestAnalyticsKeyCannotReadHazards(t *testing.T) {
	headers := map[string]string{"X-Internal-Key": "analytics-secret"}

	recorder := serve(newTestHandler(&fakeHazards{}, fakeAudit{}), http.MethodGet, "/internal/hazards", headers)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestUnreachableOwnerIsServiceUnavailable(t *testing.T) {
	hazards := &fakeHazards{getErr: query.ErrUnitUnavailable}
	headers := map[string]string{"X-Internal-Key": "internal-secret"}

	recorder := serve(newTestHandler(hazards, fakeAudit{}), http.MethodGet, "/internal/hazards/00000000-0000-0000-0000-000000000001", headers)

	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), "unit_unavailable") || recorder.Header().Get("Retry-After") == "" {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
}

func TestAuditRejectsBadTokenInAppendixShape(t *testing.T) {
	headers := map[string]string{"Authorization": "Bearer internal-secret"}

	recorder := serve(newTestHandler(&fakeHazards{}, fakeAudit{}), http.MethodGet, "/internal/audit/events", headers)

	if recorder.Code != http.StatusUnauthorized || strings.TrimSpace(recorder.Body.String()) != `{"error":{"code":"unauthorized","message":"token tidak valid"}}` {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
}

func TestAuditRejectsUnknownParameter(t *testing.T) {
	headers := map[string]string{"Authorization": "Bearer audit-secret"}

	recorder := serve(newTestHandler(&fakeHazards{}, fakeAudit{}), http.MethodGet, "/internal/audit/events?sorce=BMKG", headers)

	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"code":"bad_request"`) {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
}

func TestAuditLocationNotFound(t *testing.T) {
	headers := map[string]string{"Authorization": "Bearer audit-secret"}

	recorder := serve(newTestHandler(&fakeHazards{}, fakeAudit{}), http.MethodGet, "/internal/audit/location?hazard_id=x", headers)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestAuditLimitsConcurrentRequests(t *testing.T) {
	block := make(chan struct{})
	handler := newTestHandler(&fakeHazards{}, fakeAudit{block: block})
	headers := map[string]string{"Authorization": "Bearer audit-secret"}
	done := make(chan int, maxAuditRequests)
	for i := 0; i < maxAuditRequests; i++ {
		go func() { done <- serve(handler, http.MethodGet, "/internal/audit/events", headers).Code }()
	}
	time.Sleep(50 * time.Millisecond)

	recorder := serve(handler, http.MethodGet, "/internal/audit/events", headers)
	close(block)

	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d", recorder.Code)
	}
	for i := 0; i < maxAuditRequests; i++ {
		if code := <-done; code != http.StatusOK {
			t.Fatalf("blocked request ended with %d", code)
		}
	}
}

func TestAuditUnprocessedOmitsPartialWhenComplete(t *testing.T) {
	headers := map[string]string{"Authorization": "Bearer audit-secret"}

	recorder := serve(newTestHandler(&fakeHazards{}, fakeAudit{}), http.MethodGet, "/internal/audit/unprocessed", headers)

	if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != `{"items":[],"next_cursor":null}` {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
}
