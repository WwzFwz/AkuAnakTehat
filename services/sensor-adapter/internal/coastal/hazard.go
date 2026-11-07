// Package coastal maps a valid Sensor Pantai observation to a COASTAL HazardEvent.
package coastal

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"math"
	"strings"
	"time"

	"example.com/akuanaktehat/sensor-adapter/internal/contract"
)

// Canonical values of docs/api/hazard-event.md.
const (
	SourceSensorPantai = "SENSOR_PANTAI"
	TypeCoastal        = "COASTAL"
	hazardNamespace    = "e6173a9d-6905-5b06-bdfe-648577b84338"
)

// Severity thresholds. A critical flag from the sensor is always AWAS; the other
// levels follow the size of the anomaly. These values are the team's mapping until
// the base contract states its own.
const (
	siagaSeaLevelM   = 1.0
	siagaWaveM       = 6.0
	waspadaSeaLevelM = 0.5
	waspadaWaveM     = 3.0
)

// HazardID is UUIDv5(namespace, source+"|"+source_ref_id), as in the Aggregator.
func HazardID(sourceRefID string) string {
	namespace, _ := hex.DecodeString(strings.ReplaceAll(hazardNamespace, "-", ""))
	hash := sha1.New()
	hash.Write(namespace)
	hash.Write([]byte(SourceSensorPantai + "|" + sourceRefID))
	sum := hash.Sum(nil)[:16]
	sum[6] = (sum[6] & 0x0f) | 0x50
	sum[8] = (sum[8] & 0x3f) | 0x80
	text := hex.EncodeToString(sum)
	return text[0:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:32]
}

// SourceRefID is station_id|observed_at with observed_at as the sensor wrote it, so a
// repeated observation maps to the same HazardEvent.
func SourceRefID(obs contract.Observation) string { return obs.StationID + "|" + obs.ObservedAtText }

// Severity grades one observation.
func Severity(obs contract.Observation) string {
	level := math.Abs(obs.SeaLevelAnomaly)
	switch {
	case obs.Critical:
		return "AWAS"
	case level >= siagaSeaLevelM || obs.WaveHeight >= siagaWaveM:
		return "SIAGA"
	case level >= waspadaSeaLevelM || obs.WaveHeight >= waspadaWaveM:
		return "WASPADA"
	}
	return "NORMAL"
}

type hazardEvent struct {
	HazardID    string     `json:"hazard_id"`
	Source      string     `json:"source"`
	SourceRefID string     `json:"source_ref_id"`
	HazardType  string     `json:"hazard_type"`
	Severity    string     `json:"severity"`
	AreaName    string     `json:"area_name"`
	Latitude    float64    `json:"latitude"`
	Longitude   float64    `json:"longitude"`
	OccurredAt  string     `json:"occurred_at"`
	Attributes  attributes `json:"attributes"`
}

type attributes struct {
	ObservationID   string  `json:"observation_id"`
	StationID       string  `json:"station_id"`
	StationName     string  `json:"station_name,omitempty"`
	SeaLevelAnomaly float64 `json:"sea_level_anomaly_m"`
	WaveHeight      float64 `json:"wave_height_m"`
	Quality         string  `json:"quality"`
	Critical        bool    `json:"critical"`
}

// Build returns the hazard_id and the canonical message value without ingested_at.
func Build(obs contract.Observation, station contract.Station) (string, []byte, error) {
	ref := SourceRefID(obs)
	id := HazardID(ref)
	event := hazardEvent{HazardID: id, Source: SourceSensorPantai, SourceRefID: ref, HazardType: TypeCoastal,
		Severity: Severity(obs), AreaName: areaOf(station), Latitude: station.Latitude, Longitude: station.Longitude,
		OccurredAt: obs.ObservedAt.UTC().Format(time.RFC3339),
		Attributes: attributes{ObservationID: obs.ID, StationID: obs.StationID, StationName: station.Name,
			SeaLevelAnomaly: obs.SeaLevelAnomaly, WaveHeight: obs.WaveHeight, Quality: obs.Quality, Critical: obs.Critical}}
	payload, err := json.Marshal(event)
	return id, payload, err
}

func areaOf(station contract.Station) string {
	for _, name := range []string{station.Province, station.Name, station.ID} {
		if name != "" {
			return name
		}
	}
	return "Pesisir"
}
