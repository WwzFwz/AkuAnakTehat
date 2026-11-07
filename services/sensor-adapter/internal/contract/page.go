package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrBody is returned for a response body that cannot be read as a page; the whole
// response is set aside and counted as a failed request.
var ErrBody = errors.New("sensor response body unusable")

// Page is one GET /v1/observations response.
type Page struct {
	Items       []json.RawMessage
	NextCursor  string
	GeneratedAt time.Time
}

// BodyViolation names why a whole body was rejected.
func BodyViolation(body []byte) Violation {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || !json.Valid(trimmed) {
		return Violation{ReasonTruncatedBody, "respons terpotong atau bukan JSON utuh"}
	}
	return Violation{ReasonMalformedBody, "respons tidak berisi daftar items"}
}

// ParsePage reads items without judging them; items are validated one by one so
// a single bad item never drops its neighbours.
func ParsePage(body []byte) (Page, error) {
	var raw struct {
		Items       *[]json.RawMessage `json:"items"`
		NextCursor  *string            `json:"next_cursor"`
		GeneratedAt string             `json:"generated_at"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || raw.Items == nil {
		return Page{}, ErrBody
	}
	page := Page{Items: *raw.Items}
	if raw.NextCursor != nil {
		page.NextCursor = *raw.NextCursor
	}
	if at, err := time.Parse(time.RFC3339Nano, raw.GeneratedAt); err == nil {
		page.GeneratedAt = at.UTC()
	}
	return page, nil
}

// Station is the metadata used to place a COASTAL HazardEvent.
type Station struct {
	ID        string
	Name      string
	Province  string
	Latitude  float64
	Longitude float64
}

// Network is the set of stations from GET /v1/stations.
type Network map[string]Station

// Known implements Stations.
func (n Network) Known(id string) bool {
	_, ok := n[id]
	return ok
}

// ParseStations accepts an object with items or stations, or a bare array, and
// skips entries without an ID.
func ParseStations(body []byte) (Network, error) {
	var list []map[string]json.RawMessage
	var wrapped struct {
		Items    []map[string]json.RawMessage `json:"items"`
		Stations []map[string]json.RawMessage `json:"stations"`
	}
	if strings.HasPrefix(strings.TrimSpace(string(body)), "[") {
		if err := json.Unmarshal(body, &list); err != nil {
			return nil, ErrBody
		}
	} else if err := json.Unmarshal(body, &wrapped); err == nil {
		list = append(wrapped.Items, wrapped.Stations...)
	} else {
		return nil, ErrBody
	}
	network := Network{}
	for _, fields := range list {
		if station, ok := stationOf(fields); ok {
			network[station.ID] = station
		}
	}
	if len(network) == 0 {
		return nil, ErrBody
	}
	return network, nil
}

func stationOf(fields map[string]json.RawMessage) (Station, bool) {
	var s Station
	for _, key := range []string{"station_id", "id"} {
		if json.Unmarshal(fields[key], &s.ID) == nil && s.ID != "" {
			break
		}
	}
	_ = json.Unmarshal(fields["name"], &s.Name)
	_ = json.Unmarshal(fields["province"], &s.Province)
	_ = json.Unmarshal(fields["latitude"], &s.Latitude)
	_ = json.Unmarshal(fields["longitude"], &s.Longitude)
	return s, s.ID != ""
}
