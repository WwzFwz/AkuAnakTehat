package middleware

import "testing"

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
