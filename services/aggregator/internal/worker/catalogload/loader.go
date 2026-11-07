// Package catalogload turns a historical earthquake catalog into catalog_record
// messages. Only this package knows catalog file formats, so a new format from the
// assistants changes nothing else.
package catalogload

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Record is one catalog earthquake in the BMKG seismic shape, ready to send.
type Record struct {
	MessageID string
	HazardID  string
	Payload   []byte
}

// seismicFields are the BMKG fields of docs/api/topics.md, in the order CSV maps them.
var seismicFields = []string{"event_id", "magnitude", "depth_km", "epicenter_lat", "epicenter_lon", "region_name", "occurred_at", "potential_tsunami"}

var numericFields = map[string]bool{"magnitude": true, "depth_km": true, "epicenter_lat": true, "epicenter_lon": true}

// Read parses a catalog. format is json (array), jsonl, or csv. columns maps BMKG
// field names to CSV column names; missing entries mean the column has the field name.
func Read(input io.Reader, format string, columns map[string]string) ([]Record, error) {
	switch format {
	case "json":
		return readJSONArray(input)
	case "jsonl":
		return readJSONLines(input)
	case "csv":
		return readCSV(input, columns)
	}
	return nil, fmt.Errorf("unknown catalog format %q", format)
}

func readJSONArray(input io.Reader) ([]Record, error) {
	var raws []json.RawMessage
	if err := json.NewDecoder(input).Decode(&raws); err != nil {
		return nil, fmt.Errorf("catalog is not a JSON array: %w", err)
	}
	return recordsOf(raws)
}

func readJSONLines(input io.Reader) ([]Record, error) {
	var raws []json.RawMessage
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		if line := bytes.TrimSpace(scanner.Bytes()); len(line) > 0 {
			raws = append(raws, append(json.RawMessage(nil), line...))
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return recordsOf(raws)
}

func readCSV(input io.Reader, columns map[string]string) ([]Record, error) {
	reader := csv.NewReader(input)
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("catalog CSV has no header: %w", err)
	}
	index, err := columnIndex(header, columns)
	if err != nil {
		return nil, err
	}
	var raws []json.RawMessage
	for line := 2; ; line++ {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return recordsOf(raws)
		}
		if err != nil {
			return nil, fmt.Errorf("catalog CSV line %d: %w", line, err)
		}
		raw, err := rowToJSON(row, index)
		if err != nil {
			return nil, fmt.Errorf("catalog CSV line %d: %w", line, err)
		}
		raws = append(raws, raw)
	}
}

func columnIndex(header []string, columns map[string]string) (map[string]int, error) {
	index := map[string]int{}
	for _, field := range seismicFields {
		name := field
		if mapped, ok := columns[field]; ok {
			name = mapped
		}
		for i, column := range header {
			if strings.EqualFold(strings.TrimSpace(column), name) {
				index[field] = i
			}
		}
		if _, ok := index[field]; !ok && field != "potential_tsunami" {
			return nil, fmt.Errorf("catalog CSV has no column for %s", field)
		}
	}
	return index, nil
}

func rowToJSON(row []string, index map[string]int) (json.RawMessage, error) {
	values := map[string]any{"potential_tsunami": false}
	for field, i := range index {
		if i >= len(row) {
			return nil, fmt.Errorf("missing column for %s", field)
		}
		value, err := typedValue(field, strings.TrimSpace(row[i]))
		if err != nil {
			return nil, err
		}
		values[field] = value
	}
	return json.Marshal(values)
}

func typedValue(field, text string) (any, error) {
	switch {
	case numericFields[field]:
		return strconv.ParseFloat(text, 64)
	case field == "potential_tsunami":
		return strconv.ParseBool(text)
	}
	return text, nil
}

// recordsOf keeps the catalog bytes unchanged and derives stable identifiers, so
// loading the same catalog twice produces the same messages.
func recordsOf(raws []json.RawMessage) ([]Record, error) {
	records := make([]Record, 0, len(raws))
	for i, raw := range raws {
		var head struct {
			EventID string `json:"event_id"`
		}
		if err := json.Unmarshal(raw, &head); err != nil || head.EventID == "" {
			return nil, fmt.Errorf("catalog record %d has no event_id", i)
		}
		sum := sha256.Sum256([]byte(head.EventID))
		records = append(records, Record{MessageID: "catalog-" + hex.EncodeToString(sum[:16]),
			HazardID: hazard.NewHazardID(hazard.SourceBMKG, head.EventID), Payload: raw})
	}
	return records, nil
}
