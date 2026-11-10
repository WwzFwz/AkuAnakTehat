// Package view turns an Aggregator summary into what the page draws. It only reorders
// and labels the numbers; it never adds them up again, so they stay equal to the
// Aggregator and the Audit API.
package view

import (
	"sort"
	"strings"
	"time"

	"example.com/akuanaktehat/analytics-dashboard/internal/aggregator"
)

// hazardOrder is the order of cards, lines, and rows on the page.
var hazardOrder = []string{
	aggregator.TypeSeismic, aggregator.TypeTsunami, aggregator.TypeVolcanic,
	aggregator.TypeWildfire, aggregator.TypeCoastal,
}

var hazardLabels = map[string]string{
	aggregator.TypeSeismic:  "Gempa",
	aggregator.TypeTsunami:  "Tsunami",
	aggregator.TypeVolcanic: "Gunung api",
	aggregator.TypeWildfire: "Kebakaran hutan",
	aggregator.TypeCoastal:  "Pesisir",
}

var severityOrder = map[string]int{"NORMAL": 0, "WASPADA": 1, "SIAGA": 2, "AWAS": 3}

// PageView is what the page draws. When IsPartial is set, every number comes from the
// reachable storage units only, and Notice says so in words the page shows as is.
type PageView struct {
	Bucket       string           `json:"bucket"`
	GeneratedAt  string           `json:"generated_at"`
	Total        int              `json:"total"`
	Cards        []Card           `json:"cards"`
	Timeline     []TimelineSeries `json:"timeline"`
	BySeverity   []SeverityRow    `json:"by_severity"`
	ByArea       []AreaRow        `json:"by_area"`
	IsPartial    bool             `json:"partial"`
	MissingUnits []string         `json:"unavailable_units"`
	Notice       string           `json:"notice,omitempty"`
}

// Card is the count of one hazard type. PartOf names the type it is already counted
// in, so the page can say that tsunami is part of the earthquakes.
type Card struct {
	HazardType string `json:"hazard_type"`
	Label      string `json:"label"`
	Count      int    `json:"count"`
	PartOf     string `json:"part_of,omitempty"`
}

type TimelineSeries struct {
	HazardType string          `json:"hazard_type"`
	Label      string          `json:"label"`
	Points     []TimelinePoint `json:"points"`
}

type TimelinePoint struct {
	Start string `json:"start"`
	Count int    `json:"count"`
}

type SeverityRow struct {
	HazardType string `json:"hazard_type"`
	Label      string `json:"label"`
	Severity   string `json:"severity"`
	Count      int    `json:"count"`
}

type AreaRow struct {
	Area       string `json:"area_name"`
	HazardType string `json:"hazard_type"`
	Label      string `json:"label"`
	Count      int    `json:"count"`
}

func Build(summary aggregator.Summary) PageView {
	missing := append([]string{}, summary.UnavailableUnits...)
	return PageView{
		Bucket:       summary.Bucket,
		GeneratedAt:  summary.GeneratedAt.UTC().Format(time.RFC3339),
		Total:        summary.Total,
		Cards:        cards(summary.Totals),
		Timeline:     timeline(summary.Series),
		BySeverity:   severityRows(summary.BySeverity),
		ByArea:       areaRows(summary.ByArea),
		IsPartial:    summary.Partial,
		MissingUnits: missing,
		Notice:       notice(summary.Partial, missing),
	}
}

// notice explains an incomplete answer. A partial answer without unit names still gets
// a notice, because the numbers are incomplete either way.
func notice(partial bool, missing []string) string {
	if !partial {
		return ""
	}
	units := "sebagian unit penyimpanan"
	if len(missing) > 0 {
		units = "unit " + strings.Join(missing, ", ")
	}
	return "Angka belum lengkap: " + units + " tidak terjangkau. " +
		"Semua angka di halaman ini hanya dari unit yang terjangkau, jadi jumlah sebenarnya bisa lebih besar."
}

func cards(totals map[string]int) []Card {
	result := make([]Card, 0, len(hazardOrder))
	for _, hazardType := range hazardOrder {
		card := Card{HazardType: hazardType, Label: hazardLabels[hazardType], Count: totals[hazardType]}
		if hazardType == aggregator.TypeTsunami {
			card.PartOf = aggregator.TypeSeismic
		}
		result = append(result, card)
	}
	return result
}

// timeline keeps every hazard type, even one without events, so the chart legend
// always lists all five.
func timeline(series []aggregator.Series) []TimelineSeries {
	points := map[string][]TimelinePoint{}
	for _, entry := range series {
		for _, point := range entry.Points {
			points[entry.HazardType] = append(points[entry.HazardType],
				TimelinePoint{Start: point.Start.UTC().Format(time.RFC3339), Count: point.Count})
		}
	}
	result := make([]TimelineSeries, 0, len(hazardOrder))
	for _, hazardType := range hazardOrder {
		line := TimelineSeries{HazardType: hazardType, Label: hazardLabels[hazardType], Points: points[hazardType]}
		if line.Points == nil {
			line.Points = []TimelinePoint{}
		}
		sort.Slice(line.Points, func(i, j int) bool { return line.Points[i].Start < line.Points[j].Start })
		result = append(result, line)
	}
	return result
}

func severityRows(counts []aggregator.SeverityCount) []SeverityRow {
	rows := make([]SeverityRow, 0, len(counts))
	for _, count := range counts {
		rows = append(rows, SeverityRow{HazardType: count.HazardType, Label: labelOf(count.HazardType),
			Severity: count.Severity, Count: count.Count})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].HazardType != rows[j].HazardType {
			return rankOf(rows[i].HazardType) < rankOf(rows[j].HazardType)
		}
		return severityOrder[rows[i].Severity] < severityOrder[rows[j].Severity]
	})
	return rows
}

// areaRows keeps the Aggregator order, which is by count, largest first.
func areaRows(counts []aggregator.AreaCount) []AreaRow {
	rows := make([]AreaRow, 0, len(counts))
	for _, count := range counts {
		rows = append(rows, AreaRow{Area: count.Area, HazardType: count.HazardType,
			Label: labelOf(count.HazardType), Count: count.Count})
	}
	return rows
}

// labelOf falls back to the raw type, so a hazard type added later still shows up.
func labelOf(hazardType string) string {
	if label, ok := hazardLabels[hazardType]; ok {
		return label
	}
	return hazardType
}

func rankOf(hazardType string) int {
	for i, known := range hazardOrder {
		if known == hazardType {
			return i
		}
	}
	return len(hazardOrder)
}
