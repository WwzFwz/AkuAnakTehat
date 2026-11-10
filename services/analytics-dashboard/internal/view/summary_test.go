package view

import (
	"strings"
	"testing"
	"time"

	"example.com/akuanaktehat/analytics-dashboard/internal/aggregator"
)

func day(date string) time.Time {
	parsed, _ := time.Parse(time.RFC3339, date+"T00:00:00Z")
	return parsed
}

func sampleSummary() aggregator.Summary {
	return aggregator.Summary{
		Bucket: "day", GeneratedAt: day("2026-11-14"), Total: 160,
		Totals: map[string]int{"SEISMIC": 120, "TSUNAMI": 3, "VOLCANIC": 10, "WILDFIRE": 28, "COASTAL": 2},
		Series: []aggregator.Series{
			{HazardType: "WILDFIRE", Points: []aggregator.Point{
				{Start: day("2026-11-13"), Count: 5}, {Start: day("2026-11-12"), Count: 2},
			}},
			{HazardType: "SEISMIC", Points: []aggregator.Point{{Start: day("2026-11-13"), Count: 41}}},
		},
		BySeverity: []aggregator.SeverityCount{
			{HazardType: "WILDFIRE", Severity: "AWAS", Count: 1},
			{HazardType: "SEISMIC", Severity: "SIAGA", Count: 4},
			{HazardType: "SEISMIC", Severity: "WASPADA", Count: 30},
		},
		ByArea: []aggregator.AreaCount{
			{Area: "Selatan Jawa", HazardType: "SEISMIC", Count: 12},
			{Area: "Kalimantan Tengah", HazardType: "WILDFIRE", Count: 9},
		},
	}
}

func TestTotalExcludesTsunami(t *testing.T) {
	page := Build(sampleSummary())

	if page.Total != 160 {
		t.Fatalf("total %d", page.Total)
	}
}

func TestCardsFollowTheHazardOrder(t *testing.T) {
	page := Build(sampleSummary())

	got := []string{}
	for _, card := range page.Cards {
		got = append(got, card.HazardType)
	}
	if want := "SEISMIC TSUNAMI VOLCANIC WILDFIRE COASTAL"; strings.Join(got, " ") != want {
		t.Fatalf("cards %v", got)
	}
}

func TestTsunamiCardSaysItIsPartOfEarthquakes(t *testing.T) {
	page := Build(sampleSummary())

	tsunami := page.Cards[1]
	if tsunami.Label != "Tsunami" || tsunami.Count != 3 || tsunami.PartOf != "SEISMIC" {
		t.Fatalf("card %+v", tsunami)
	}
}

func TestOtherCardsAreNotPartOfAnotherType(t *testing.T) {
	page := Build(sampleSummary())

	if page.Cards[0].PartOf != "" || page.Cards[3].PartOf != "" {
		t.Fatalf("cards %+v", page.Cards)
	}
}

func TestTimelineListsEveryHazardType(t *testing.T) {
	page := Build(sampleSummary())

	if len(page.Timeline) != 5 || page.Timeline[2].HazardType != "VOLCANIC" || len(page.Timeline[2].Points) != 0 {
		t.Fatalf("timeline %+v", page.Timeline)
	}
}

func TestTimelinePointsAreSortedByTime(t *testing.T) {
	page := Build(sampleSummary())

	wildfire := page.Timeline[3].Points
	if len(wildfire) != 2 || wildfire[0].Start != "2026-11-12T00:00:00Z" || wildfire[1].Count != 5 {
		t.Fatalf("points %+v", wildfire)
	}
}

func TestSeverityRowsFollowHazardThenSeverity(t *testing.T) {
	page := Build(sampleSummary())

	got := []string{}
	for _, row := range page.BySeverity {
		got = append(got, row.HazardType+"/"+row.Severity)
	}
	if want := "SEISMIC/WASPADA SEISMIC/SIAGA WILDFIRE/AWAS"; strings.Join(got, " ") != want {
		t.Fatalf("rows %v", got)
	}
}

func TestAreaRowsKeepTheAggregatorOrder(t *testing.T) {
	page := Build(sampleSummary())

	if page.ByArea[0].Area != "Selatan Jawa" || page.ByArea[1].Label != "Kebakaran hutan" || page.ByArea[1].Count != 9 {
		t.Fatalf("areas %+v", page.ByArea)
	}
}

func TestUnknownHazardTypeKeepsItsName(t *testing.T) {
	summary := sampleSummary()
	summary.ByArea = []aggregator.AreaCount{{Area: "Palu", HazardType: "FLOOD", Count: 1}}

	page := Build(summary)

	if page.ByArea[0].Label != "FLOOD" {
		t.Fatalf("label %q", page.ByArea[0].Label)
	}
}

func TestEmptySummaryGivesEmptyLists(t *testing.T) {
	page := Build(aggregator.Summary{Totals: map[string]int{}})

	if page.BySeverity == nil || page.ByArea == nil || page.Timeline[0].Points == nil {
		t.Fatalf("page %+v", page)
	}
}
