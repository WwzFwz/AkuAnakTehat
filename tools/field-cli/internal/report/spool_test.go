package report

import (
	"errors"
	"testing"
)

func sample(t *testing.T) Report {
	t.Helper()
	id, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	return Report{ReportID: id, ObservedAt: "2026-11-14T00:10:00Z", Category: "damage", AreaName: "Palu",
		Latitude: -0.8917, Longitude: 119.8707, Description: "Jembatan utama retak."}
}

func TestSavedReportIsPendingUntilAccepted(t *testing.T) {
	spool, err := OpenSpool(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := sample(t)

	if err := spool.Save(r); err != nil {
		t.Fatal(err)
	}
	before, _ := spool.Pending()
	if err := spool.MarkAccepted(r.ReportID); err != nil {
		t.Fatal(err)
	}
	after, _ := spool.Pending()

	if len(before) != 1 || before[0].ReportID != r.ReportID || len(after) != 0 {
		t.Fatalf("before=%v after=%v", before, after)
	}
}

func TestPendingSurvivesReopeningTheSpool(t *testing.T) {
	dir := t.TempDir()
	first, _ := OpenSpool(dir)
	r := sample(t)
	_ = first.Save(r)

	second, _ := OpenSpool(dir)
	pending, err := second.Pending()

	if err != nil || len(pending) != 1 || pending[0] != r {
		t.Fatalf("pending=%v err=%v", pending, err)
	}
}

func TestSaveRejectsAnInvalidReport(t *testing.T) {
	spool, _ := OpenSpool(t.TempDir())
	r := sample(t)
	r.Category = "rumor"

	err := spool.Save(r)
	pending, _ := spool.Pending()

	if !errors.Is(err, ErrInvalidReport) || len(pending) != 0 {
		t.Fatalf("err=%v pending=%v", err, pending)
	}
}

func TestNewIDIsAVersion4UUID(t *testing.T) {
	id, err := NewID()

	if err != nil || !uuidShape.MatchString(id) || id[14] != '4' {
		t.Fatalf("id=%q err=%v", id, err)
	}
}

func TestValidateChecksRangesAndTime(t *testing.T) {
	cases := map[string]func(*Report){
		"latitude":    func(r *Report) { r.Latitude = 91 },
		"observed_at": func(r *Report) { r.ObservedAt = "yesterday" },
		"area":        func(r *Report) { r.AreaName = " " },
		"hazard_id":   func(r *Report) { r.HazardID = "not-a-uuid" },
	}
	for name, change := range cases {
		r := sample(t)
		change(&r)

		if err := r.Validate(); !errors.Is(err, ErrInvalidReport) {
			t.Fatalf("%s: err=%v", name, err)
		}
	}
}
