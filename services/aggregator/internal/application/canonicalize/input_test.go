package canonicalize

import (
	"errors"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"strings"
	"testing"
)

const volcanicRecord = `{"report_id":"VR-1","volcano_id":"v","alert_level":"Siaga","eruption_count_24h":2,"ash_column_height_m":100,"reported_at":"2026-09-01T00:00:00Z"}`

func TestDecodeReportsChangedFieldType(t *testing.T) {
	body := `[` + strings.Replace(volcanicRecord, `"alert_level":"Siaga"`, `"alert_level":3`, 1) + `]`

	items, err := Decode(VolcanicEndpoint, []byte(body), nil)

	if err != nil || !errors.Is(items[0].Err, ErrSchemaIncompatible) {
		t.Fatalf("got %v / %v", err, items[0].Err)
	}
	if items[0].Err.Error() != "schema_incompatible: field 'alert_level' berubah dari string menjadi number" {
		t.Fatalf("reason %q", items[0].Err)
	}
}

func TestDecodeReportsMissingRequiredField(t *testing.T) {
	body := `[` + strings.Replace(volcanicRecord, `"volcano_id":"v"`, `"volcano_code":"v"`, 1) + `]`

	items, _ := Decode(VolcanicEndpoint, []byte(body), nil)

	if items[0].Err == nil || items[0].Err.Error() != "schema_incompatible: field wajib 'volcano_id' hilang" {
		t.Fatalf("reason %v", items[0].Err)
	}
}

func TestDecodeKeepsHazardIDWhenLaterFieldFails(t *testing.T) {
	body := `[` + strings.Replace(volcanicRecord, `"eruption_count_24h":2`, `"eruption_count_24h":"2"`, 1) + `]`

	items, _ := Decode(VolcanicEndpoint, []byte(body), nil)

	if items[0].HazardID != hazard.NewHazardID("PVMBG", "VR-1") {
		t.Fatalf("hazard id %q", items[0].HazardID)
	}
	if items[0].RefID != "VR-1" {
		t.Fatalf("ref id %q", items[0].RefID)
	}
}

func TestDecodeRejectsWholeTruncatedBody(t *testing.T) {
	_, err := Decode(VolcanicEndpoint, []byte(`[`+volcanicRecord), nil)

	if !errors.Is(err, ErrTruncated) {
		t.Fatalf("got %v", err)
	}
}

func TestDecodeRejectsNonIntegerEruptionCount(t *testing.T) {
	body := `[` + strings.Replace(volcanicRecord, `"eruption_count_24h":2`, `"eruption_count_24h":2.5`, 1) + `]`

	items, _ := Decode(VolcanicEndpoint, []byte(body), nil)

	if !errors.Is(items[0].Err, ErrInvalidValue) {
		t.Fatalf("got %v", items[0].Err)
	}
}

func TestDecodeWarningUsesRelatedQuakeAsHazard(t *testing.T) {
	body := `[{"warning_id":"W1","related_event_id":"E1","threat_level":"Siaga","affected_zones":["z"],"estimated_arrival":"2026-09-01T00:10:00Z"}]`

	items, _ := Decode(WarningEndpoint, []byte(body), nil)

	if items[0].Err != nil || items[0].HazardID != DecodeRecord(SeismicEndpoint, []byte(`{"event_id":"E1"}`), nil).HazardID {
		t.Fatalf("warning hazard %q err %v", items[0].HazardID, items[0].Err)
	}
}
