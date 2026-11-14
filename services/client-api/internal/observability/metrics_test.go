package observability

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fixedAdmission struct{}

func (fixedAdmission) InFlight(class string) int {
	if class == "field-team" {
		return 3
	}
	return 0
}

func (fixedAdmission) Rejected(class, reason string) uint64 {
	if class == "media" && reason == "overloaded" {
		return 7
	}
	return 0
}

func (fixedAdmission) Limit() int { return 42 }

func TestAdmissionLimitIsExposed(t *testing.T) {
	body := scrapeAdmission()

	want := `bnpb_admission_limit{service="client-api"} 42`
	if !strings.Contains(body, want) {
		t.Fatalf("missing %s in\n%s", want, body)
	}
}

func scrapeAdmission() string {
	metrics := NewMetrics()
	metrics.WatchAdmission(fixedAdmission{}, []string{"field-team", "media"}, []string{"rate_limited", "overloaded"})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	WithMetricsRoute(metrics, http.NotFoundHandler()).ServeHTTP(recorder, request)
	return recorder.Body.String()
}

func TestInFlightIsExposedPerClass(t *testing.T) {
	body := scrapeAdmission()

	want := `bnpb_admission_in_flight{class="field-team",service="client-api"} 3`
	if !strings.Contains(body, want) {
		t.Fatalf("missing %s in\n%s", want, body)
	}
}

func TestRejectionsAreExposedPerClassAndReason(t *testing.T) {
	body := scrapeAdmission()

	want := `bnpb_admission_rejected_total{class="media",reason="overloaded",service="client-api"} 7`
	if !strings.Contains(body, want) {
		t.Fatalf("missing %s in\n%s", want, body)
	}
}

func TestRefusedRecordIsCountedAsError(t *testing.T) {
	metrics := NewMetrics()

	metrics.ObserveProduced("bnpb.field-reports.v1", errors.New("not enough replicas"))

	recorder := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	want := `bnpb_kafka_records_produced_total{outcome="error",service="client-api",topic="bnpb.field-reports.v1"} 1`
	if !strings.Contains(recorder.Body.String(), want) {
		t.Fatalf("missing %s in\n%s", want, recorder.Body.String())
	}
}

func TestEveryClassAndReasonHasASeries(t *testing.T) {
	body := scrapeAdmission()

	if got := strings.Count(body, "bnpb_admission_rejected_total{"); got != 4 {
		t.Fatalf("series %d in\n%s", got, body)
	}
}
