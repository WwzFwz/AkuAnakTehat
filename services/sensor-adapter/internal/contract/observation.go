// Package contract checks Sensor Pantai data against the base contract. Every rule is
// general: no rule depends on an ID, seed, order, or pattern of a practice profile.
package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

// Violation reasons, also used as the label of bnpb_sensor_violations_total.
const (
	ReasonMalformed      = "malformed_item"
	ReasonMissingField   = "missing_field"
	ReasonWrongType      = "wrong_type"
	ReasonOutOfRange     = "out_of_range"
	ReasonUnknownStation = "unknown_station"
	ReasonFutureObserved = "future_observed_at"
	ReasonBadQuality     = "bad_quality"
	ReasonTruncatedBody  = "truncated_response"
	ReasonMalformedBody  = "malformed_response"
)

// Observation is one item that passed every rule.
type Observation struct {
	ID              string
	StationID       string
	ObservedAtText  string
	ObservedAt      time.Time
	SeaLevelAnomaly float64
	WaveHeight      float64
	Quality         string
	Critical        bool
	Raw             json.RawMessage
}

// Violation says why an item was set aside.
type Violation struct {
	Reason string
	Detail string
}

func (v *Violation) Error() string { return v.Reason + ": " + v.Detail }

// Limits are the ranges and values the contract accepts; they come from config.
type Limits struct {
	SeaLevelMin, SeaLevelMax float64
	WaveMin, WaveMax         float64
	FutureTolerance          time.Duration
	Qualities                map[string]bool
}

// Stations tells whether a station ID belongs to the network.
type Stations interface{ Known(id string) bool }

// Check describes the context one item is judged in.
type Check struct {
	Stations    Stations
	GeneratedAt time.Time
	Limits      Limits
}

// Validate returns the observation, or the first rule it breaks.
func Validate(raw json.RawMessage, check Check) (Observation, *Violation) {
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return Observation{}, &Violation{ReasonMalformed, "item bukan object JSON"}
	}
	obs, violation := readFields(fields)
	if violation != nil {
		return Observation{}, violation
	}
	obs.Raw = append(json.RawMessage(nil), raw...)
	return obs, checkValues(obs, check)
}

func readFields(fields map[string]json.RawMessage) (Observation, *Violation) {
	r := &reader{fields: fields}
	obs := Observation{ID: r.text("observation_id"), StationID: r.text("station_id"), ObservedAtText: r.text("observed_at")}
	obs.SeaLevelAnomaly, obs.WaveHeight = r.number("sea_level_anomaly_m"), r.number("wave_height_m")
	obs.Quality, obs.Critical = r.text("quality"), r.boolean("critical")
	if r.violation != nil {
		return obs, r.violation
	}
	at, err := time.Parse(time.RFC3339, obs.ObservedAtText)
	if err != nil {
		return obs, &Violation{ReasonWrongType, "observed_at bukan waktu RFC 3339"}
	}
	obs.ObservedAt = at.UTC()
	return obs, nil
}

func checkValues(obs Observation, check Check) *Violation {
	limits := check.Limits
	switch {
	case !check.Stations.Known(obs.StationID):
		return &Violation{ReasonUnknownStation, fmt.Sprintf("station_id %q tidak terdaftar", obs.StationID)}
	case obs.SeaLevelAnomaly < limits.SeaLevelMin || obs.SeaLevelAnomaly > limits.SeaLevelMax:
		return &Violation{ReasonOutOfRange, fmt.Sprintf("sea_level_anomaly_m %g di luar rentang", obs.SeaLevelAnomaly)}
	case obs.WaveHeight < limits.WaveMin || obs.WaveHeight > limits.WaveMax:
		return &Violation{ReasonOutOfRange, fmt.Sprintf("wave_height_m %g di luar rentang", obs.WaveHeight)}
	case !limits.Qualities[obs.Quality]:
		return &Violation{ReasonBadQuality, fmt.Sprintf("quality %q tidak dikenal", obs.Quality)}
	case !check.GeneratedAt.IsZero() && obs.ObservedAt.After(check.GeneratedAt.Add(limits.FutureTolerance)):
		return &Violation{ReasonFutureObserved, "observed_at melewati generated_at sensor"}
	}
	return nil
}

// reader keeps the first problem it meets, so one item reports one reason.
type reader struct {
	fields    map[string]json.RawMessage
	violation *Violation
}

func (r *reader) raw(name string) (json.RawMessage, bool) {
	value, ok := r.fields[name]
	if r.violation != nil {
		return nil, false
	}
	if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		r.violation = &Violation{ReasonMissingField, name + " tidak ada"}
		return nil, false
	}
	return value, true
}

func (r *reader) text(name string) string {
	value, ok := r.raw(name)
	var text string
	if ok && (json.Unmarshal(value, &text) != nil || text == "") {
		r.violation = &Violation{ReasonWrongType, name + " harus string tidak kosong"}
	}
	return text
}

func (r *reader) number(name string) float64 {
	value, ok := r.raw(name)
	var number float64
	if ok && (len(value) == 0 || value[0] == '"' || json.Unmarshal(value, &number) != nil) {
		r.violation = &Violation{ReasonWrongType, name + " harus angka"}
	}
	return number
}

func (r *reader) boolean(name string) bool {
	value, ok := r.raw(name)
	var flag bool
	if ok && json.Unmarshal(value, &flag) != nil {
		r.violation = &Violation{ReasonWrongType, name + " harus boolean"}
	}
	return flag
}
