package breaking

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

const reports = `[{"report_id":"R1","volcano_id":"V1","alert_level":"Siaga","eruption_count_24h":1,"ash_column_height_m":5,"reported_at":"2026-11-01T00:00:00Z"}]`

func decodeFirst(t *testing.T, body []byte) map[string]json.RawMessage {
	t.Helper()
	var records []map[string]json.RawMessage
	if err := json.Unmarshal(body, &records); err != nil || len(records) != 1 {
		t.Fatalf("records %v err %v", records, err)
	}
	return records[0]
}

func TestRenameMovesAlertLevel(t *testing.T) {
	body, err := Apply(Rename, []byte(reports))

	record := decodeFirst(t, body)
	if err != nil || record["alert_level"] != nil || string(record["level"]) != `"Siaga"` {
		t.Fatalf("record %v", record)
	}
}

func TestTypeChangeTurnsAlertLevelIntoNumber(t *testing.T) {
	body, _ := Apply(TypeChange, []byte(reports))

	if string(decodeFirst(t, body)["alert_level"]) != "3" {
		t.Fatalf("body %s", body)
	}
}

func TestMissingFieldDropsVolcano(t *testing.T) {
	body, _ := Apply(MissingField, []byte(reports))

	if decodeFirst(t, body)["volcano_id"] != nil {
		t.Fatalf("body %s", body)
	}
}

func TestMalformedModes(t *testing.T) {
	truncated, _ := Apply(Truncated, []byte(reports))
	deep, _ := Apply(Deep, []byte(reports))
	invalid, _ := Apply(InvalidUTF8, []byte(reports))
	oversized, _ := Apply(Oversized, []byte(reports))

	if json.Valid(truncated) || strings.Count(string(deep), "[") != 100 || utf8.Valid(invalid) || len(oversized) <= 16<<20 {
		t.Fatal("a malformed mode produced a well-formed body")
	}
	if !json.Valid(oversized) {
		t.Fatal("oversized body must stay valid JSON")
	}
}

func TestUnknownModeIsRejected(t *testing.T) {
	if Valid("shuffle") {
		t.Fatal("unknown mode accepted")
	}
}
