package middleware

import (
	"testing"
	"time"
)

// overloadedAdmission has seen one overload signal at a fixed time.
func overloadedAdmission(capacity, reserved int) (*Admission, *time.Time) {
	now := time.Date(2026, 11, 14, 6, 0, 0, 0, time.UTC)
	admission := NewAdmission(capacity, reserved)
	admission.now = func() time.Time { return now }
	admission.Observe(true)
	return admission, &now
}

func TestOverloadTurnsMediaAwayBeforeFieldTeam(t *testing.T) {
	admission, _ := overloadedAdmission(20, 9) // the limit drops to 10, Media keeps 1 slot
	admission.Acquire(ClassMedia)

	_, media := admission.Acquire(ClassMedia)
	_, field := admission.Acquire(ClassField)

	if media || !field || admission.Limit() != 10 {
		t.Fatalf("media admitted %v, field admitted %v, limit %d", media, field, admission.Limit())
	}
}

func TestOverloadNeverTakesTheReservedSlots(t *testing.T) {
	admission, now := overloadedAdmission(10, 6)
	for i := 0; i < 5; i++ {
		*now = now.Add(2 * decreaseCooldown)
		admission.Observe(true)
	}

	if admission.Limit() != 6 {
		t.Fatalf("limit %d; want the 6 reserved slots", admission.Limit())
	}
}

func TestBurstOfTimeoutsCutsTheLimitOnce(t *testing.T) {
	admission, _ := overloadedAdmission(100, 20)
	admission.Observe(true)
	admission.Observe(true)

	if admission.Limit() != 50 {
		t.Fatalf("limit %d; want one cut to 50", admission.Limit())
	}
}

func TestSuccessesGrowTheLimitSlowlyBackToCapacity(t *testing.T) {
	admission, _ := overloadedAdmission(20, 2) // the limit drops to 10
	for i := 0; i < 10; i++ {
		admission.Observe(false)
	}
	afterOneRound := admission.Limit()
	for i := 0; i < 1000; i++ {
		admission.Observe(false)
	}

	if afterOneRound != 10 || admission.Limit() != 20 {
		t.Fatalf("limit %d after 10 answers and %d after 1010; want about one slot per round, then capacity 20", afterOneRound, admission.Limit())
	}
}

func TestUnknownSubjectGetsMediaClass(t *testing.T) {
	class := ClassOf("load-test")

	if class != "media" {
		t.Fatalf("class %q", class)
	}
}

func TestFieldTeamAndOpsKeepTheirClass(t *testing.T) {
	field, ops := ClassOf("field-team"), ClassOf("bnpb-ops")

	if field != "field-team" || ops != "bnpb-ops" {
		t.Fatalf("classes %q %q", field, ops)
	}
}

func TestMediaIsAdmittedWhileUnreservedSlotsAreFree(t *testing.T) {
	admission := NewAdmission(3, 1)
	admission.Acquire(ClassMedia)

	_, ok := admission.Acquire(ClassMedia)

	if !ok {
		t.Fatal("second Media request rejected with one unreserved slot free")
	}
}

func TestMediaIsRejectedWhenOnlyReservedSlotsRemain(t *testing.T) {
	admission := NewAdmission(3, 1)
	admission.Acquire(ClassMedia)
	admission.Acquire(ClassMedia)

	_, ok := admission.Acquire(ClassMedia)

	if ok {
		t.Fatal("Media took a reserved slot")
	}
}

func TestFieldTeamTakesAReservedSlot(t *testing.T) {
	admission := NewAdmission(3, 1)
	admission.Acquire(ClassMedia)
	admission.Acquire(ClassMedia)

	_, ok := admission.Acquire(ClassField)

	if !ok {
		t.Fatal("Tim Lapangan rejected while a reserved slot was free")
	}
}

func TestEveryClassIsRejectedWhenAllSlotsAreTaken(t *testing.T) {
	admission := NewAdmission(2, 1)
	admission.Acquire(ClassField)
	admission.Acquire(ClassOps)

	_, ok := admission.Acquire(ClassField)

	if ok {
		t.Fatal("admitted beyond capacity")
	}
}

func TestReleaseFreesTheSlot(t *testing.T) {
	admission := NewAdmission(2, 1)
	release, _ := admission.Acquire(ClassMedia)

	release()

	if _, ok := admission.Acquire(ClassMedia); !ok {
		t.Fatal("slot not freed")
	}
}

func TestSecondReleaseFreesNothingMore(t *testing.T) {
	admission := NewAdmission(2, 0)
	release, _ := admission.Acquire(ClassField)
	admission.Acquire(ClassField)

	release()
	release()

	if got := admission.InFlight(ClassField); got != 1 {
		t.Fatalf("in flight %d", got)
	}
}

func TestInFlightCountsPerClass(t *testing.T) {
	admission := NewAdmission(5, 1)
	admission.Acquire(ClassMedia)
	admission.Acquire(ClassField)

	media, field := admission.InFlight(ClassMedia), admission.InFlight(ClassField)

	if media != 1 || field != 1 {
		t.Fatalf("media %d field %d", media, field)
	}
}
