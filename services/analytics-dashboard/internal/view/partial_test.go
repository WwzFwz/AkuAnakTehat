package view

import (
	"strings"
	"testing"
)

func TestCompleteSummaryHasNoNotice(t *testing.T) {
	page := Build(sampleSummary())

	if page.IsPartial || page.Notice != "" || len(page.MissingUnits) != 0 {
		t.Fatalf("page %+v", page)
	}
}

func TestCompleteSummaryListsNoMissingUnits(t *testing.T) {
	page := Build(sampleSummary())

	if page.MissingUnits == nil {
		t.Fatal("missing units must be an empty list, not null")
	}
}

func TestPartialSummaryIsMarked(t *testing.T) {
	summary := sampleSummary()
	summary.Partial, summary.UnavailableUnits = true, []string{"shard-2"}

	page := Build(summary)

	if !page.IsPartial || len(page.MissingUnits) != 1 || page.MissingUnits[0] != "shard-2" {
		t.Fatalf("page %+v", page)
	}
}

func TestPartialNoticeNamesTheMissingUnits(t *testing.T) {
	summary := sampleSummary()
	summary.Partial, summary.UnavailableUnits = true, []string{"shard-2", "shard-3"}

	page := Build(summary)

	if !strings.Contains(page.Notice, "belum lengkap") || !strings.Contains(page.Notice, "shard-2, shard-3") {
		t.Fatalf("notice %q", page.Notice)
	}
}

func TestPartialWithoutUnitNamesStillHasANotice(t *testing.T) {
	summary := sampleSummary()
	summary.Partial = true

	page := Build(summary)

	if !strings.Contains(page.Notice, "belum lengkap") {
		t.Fatalf("notice %q", page.Notice)
	}
}

func TestPartialSummaryKeepsTheNumbersAsSent(t *testing.T) {
	summary := sampleSummary()
	summary.Partial, summary.UnavailableUnits = true, []string{"shard-2"}

	page := Build(summary)

	if page.Total != 160 || page.Cards[0].Count != 120 {
		t.Fatalf("total %d seismic %d", page.Total, page.Cards[0].Count)
	}
}

func TestMissingUnitsAreACopy(t *testing.T) {
	summary := sampleSummary()
	summary.Partial, summary.UnavailableUnits = true, []string{"shard-2"}

	page := Build(summary)
	summary.UnavailableUnits[0] = "changed"

	if page.MissingUnits[0] != "shard-2" {
		t.Fatalf("units %v", page.MissingUnits)
	}
}
