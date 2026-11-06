// Package breaking turns a correct /volcanic-reports body into the broken shapes of
// P3: incompatible schema changes and malformed payloads. It is pure, so every mode
// is tested without a server.
package breaking

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// Modes of POST /admin/schema-version, as documented in docs/api/mock-http.md.
const (
	None         = "none"
	Rename       = "rename"
	TypeChange   = "type_change"
	MissingField = "missing_field"
	Truncated    = "truncated"
	Deep         = "deep"
	InvalidUTF8  = "invalid_utf8"
	Oversized    = "oversized"
)

// ErrUnknownMode means the admin asked for a mode this mock does not have.
var ErrUnknownMode = errors.New("unknown breaking mode")

// OversizedBytes is just above the 15 MiB the Aggregator forwards whole.
const OversizedBytes = 16<<20 + 1

// deepLevels exceeds the Aggregator nesting limit of 64.
const deepLevels = 100

var alertNumbers = map[string]int{"Normal": 1, "Waspada": 2, "Siaga": 3, "Awas": 4}

// Valid reports whether mode is known.
func Valid(mode string) bool {
	switch mode {
	case None, Rename, TypeChange, MissingField, Truncated, Deep, InvalidUTF8, Oversized:
		return true
	}
	return false
}

// Apply returns body broken according to mode. body must be a JSON array of reports.
func Apply(mode string, body []byte) ([]byte, error) {
	switch mode {
	case None, "":
		return body, nil
	case Rename, TypeChange, MissingField:
		return changeRecords(mode, body)
	case Truncated:
		return body[:len(body)/2], nil
	case Deep:
		return []byte(strings.Repeat("[", deepLevels) + strings.Repeat("]", deepLevels)), nil
	case InvalidUTF8:
		return append([]byte(`[{"report_id":"bad-`), 0xff, 0xfe, '"', '}', ']'), nil
	case Oversized:
		return padded(body), nil
	}
	return nil, ErrUnknownMode
}

func changeRecords(mode string, body []byte) ([]byte, error) {
	var records []map[string]json.RawMessage
	if err := json.Unmarshal(body, &records); err != nil {
		return nil, err
	}
	for _, record := range records {
		changeRecord(mode, record)
	}
	return json.Marshal(records)
}

func changeRecord(mode string, record map[string]json.RawMessage) {
	switch mode {
	case Rename:
		record["level"] = record["alert_level"]
		delete(record, "alert_level")
	case TypeChange:
		var level string
		if json.Unmarshal(record["alert_level"], &level) == nil {
			record["alert_level"] = json.RawMessage(strings.TrimSpace(string(mustJSON(alertNumbers[level]))))
		}
	case MissingField:
		delete(record, "volcano_id")
	}
}

// padded keeps the body valid JSON by adding a long string to the first report, so
// only its size is wrong.
func padded(body []byte) []byte {
	filler := bytes.Repeat([]byte("x"), OversizedBytes)
	return append(append([]byte(`[{"padding":"`), filler...), []byte(`"}]`)...)
}

func mustJSON(value int) []byte {
	encoded, _ := json.Marshal(value)
	return encoded
}
