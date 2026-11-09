package middleware

import "testing"

func TestRejectionsAreCountedPerClassAndReason(t *testing.T) {
	limits := New(100, 100, NewAdmission(1, 0))
	limits.Enter("field-team")

	limits.Enter("media")

	if got := limits.Rejected("media", "overloaded"); got != 1 {
		t.Fatalf("media overloaded %d", got)
	}
	if got := limits.Rejected("field-team", "overloaded"); got != 0 {
		t.Fatalf("field-team overloaded %d", got)
	}
}

func TestRateRejectionIsCountedAsRateLimited(t *testing.T) {
	limits := New(1, 1, NewAdmission(5, 0))
	release, _ := limits.Enter("bnpb-ops")
	release()

	limits.Enter("bnpb-ops")

	if got := limits.Rejected("bnpb-ops", "rate_limited"); got != 1 {
		t.Fatalf("rate limited %d", got)
	}
}

func TestRateRejectionFreesTheSlot(t *testing.T) {
	limits := New(1, 1, NewAdmission(5, 0))
	release, _ := limits.Enter("bnpb-ops")
	release()

	limits.Enter("bnpb-ops")

	if got := limits.InFlight("bnpb-ops"); got != 0 {
		t.Fatalf("in flight %d", got)
	}
}

func TestReasonsNameTheMetricLabels(t *testing.T) {
	rate, overloaded := RateLimited.String(), ConcurrencyLimited.String()

	if rate != "rate_limited" || overloaded != "overloaded" {
		t.Fatalf("reasons %q %q", rate, overloaded)
	}
}
