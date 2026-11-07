package coastal

import (
	"encoding/json"
	"testing"
	"time"

	"example.com/akuanaktehat/sensor-adapter/internal/contract"
)

func TestHazardIDMatchesContractExample(t *testing.T) {
	id := HazardID("buoy-01|2026-11-14T00:00:00Z")

	if id != "37e12ab2-9343-5719-af7d-6e21e8043fcb" {
		t.Fatalf("hazard_id %s", id)
	}
}

func TestSeverityOfCriticalIsAwas(t *testing.T) {
	severity := Severity(contract.Observation{Critical: true})

	if severity != "AWAS" {
		t.Fatalf("severity %s", severity)
	}
}

func TestSeverityGrowsWithAnomaly(t *testing.T) {
	cases := map[float64]string{0.1: "NORMAL", -0.6: "WASPADA", 1.2: "SIAGA"}
	for level, want := range cases {
		if got := Severity(contract.Observation{SeaLevelAnomaly: level}); got != want {
			t.Fatalf("level %g severity %s want %s", level, got, want)
		}
	}
}

func TestBuildUsesStationAndObservation(t *testing.T) {
	obs := contract.Observation{ID: "obs-1", StationID: "stn-a", ObservedAtText: "2026-11-14T00:00:00Z",
		ObservedAt: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC), WaveHeight: 7, Quality: "ok"}
	station := contract.Station{ID: "stn-a", Province: "Jawa Tengah", Latitude: -7.7, Longitude: 109}

	id, payload, err := Build(obs, station)

	var event hazardEvent
	_ = json.Unmarshal(payload, &event)
	if err != nil || id != HazardID("stn-a|2026-11-14T00:00:00Z") || event.AreaName != "Jawa Tengah" ||
		event.Severity != "SIAGA" || event.HazardType != "COASTAL" {
		t.Fatalf("event %+v err %v", event, err)
	}
}
