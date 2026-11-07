package fire

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// memoryLoader plays the role of storage: tests feed it every Drain result.
type memoryLoader struct {
	detections map[string]Detection
	groups     map[int64]GroupRecord
}

func newMemoryLoader() *memoryLoader {
	return &memoryLoader{detections: map[string]Detection{}, groups: map[int64]GroupRecord{}}
}

func (m *memoryLoader) Detection(key string) (Detection, bool, error) {
	d, ok := m.detections[key]
	return d, ok, nil
}

func (m *memoryLoader) Group(id int64) (GroupRecord, []Detection, error) {
	var list []Detection
	for _, d := range m.detections {
		if d.Group == id && d.Status == Included {
			list = append(list, d)
		}
	}
	return m.groups[id], list, nil
}

func (m *memoryLoader) RefTaken(ref string) (bool, error) {
	for _, g := range m.groups {
		if g.Ref == ref {
			return true, nil
		}
	}
	return false, nil
}

func (m *memoryLoader) store(c Changes) {
	for _, d := range c.Detections {
		m.detections[d.Key] = d
	}
	for _, g := range c.Groups {
		m.groups[g.ID] = g
	}
	for _, id := range c.DroppedGroups {
		delete(m.groups, id)
	}
}

type fixedArea string

func (f fixedArea) Nearest(float64, float64) string { return string(f) }

// base is 2026-11-13T00:00Z in Unix minutes.
var base = time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC).Unix() / 60

func det(satellite string, minute int64, lat, lon float64) Detection {
	return Detection{Key: fmt.Sprintf("%s|%d|%.5f|%.5f", satellite, minute, lat, lon), Satellite: satellite,
		Minute: base + minute, Latitude: lat, Longitude: lon, Confidence: ConfidenceNominal, FRPHundredths: 100}
}

func newEngine() (*Engine, *memoryLoader) {
	loader := newMemoryLoader()
	return NewEngine(Snapshot{Clock: NewClock(360)}, loader, fixedArea("Kalimantan Tengah")), loader
}

func apply(t *testing.T, e *Engine, detections ...Detection) {
	t.Helper()
	for _, d := range detections {
		if err := e.Detect(d, Trigger{}); err != nil {
			t.Fatal(err)
		}
	}
}

func drain(t *testing.T, e *Engine, loader *memoryLoader) Changes {
	t.Helper()
	changes, err := e.Drain()
	if err != nil {
		t.Fatal(err)
	}
	loader.store(changes)
	return changes
}

func decode(t *testing.T, out Outgoing) hazardEvent {
	t.Helper()
	var event hazardEvent
	if err := json.Unmarshal(out.Payload, &event); err != nil {
		t.Fatal(err)
	}
	return event
}

func TestTwoLinkedDetectionsFromTwoSatellitesFormOneFire(t *testing.T) {
	e, loader := newEngine()
	apply(t, e, det("N20", 0, -2.0, 113.0), det("N21", 5, -2.004, 113.0))

	changes := drain(t, e, loader)

	event := decode(t, changes.Outgoing[0])
	if len(changes.Outgoing) != 1 || event.Attributes.DetectionCount != 2 || len(event.Attributes.Satellites) != 2 ||
		event.Attributes.FireStatus != StatusActive {
		t.Fatalf("changes %+v event %+v", changes.Outgoing, event)
	}
}

func TestSingleDetectionIsNotAFire(t *testing.T) {
	e, loader := newEngine()
	apply(t, e, det("N20", 0, -2.0, 113.0))

	changes := drain(t, e, loader)

	if len(changes.Outgoing) != 0 || len(changes.Groups) != 1 || changes.Groups[0].Size != 1 {
		t.Fatalf("changes %+v", changes)
	}
}

func TestLowConfidenceDetectionIsExcluded(t *testing.T) {
	e, loader := newEngine()
	low := det("N20", 5, -2.004, 113.0)
	low.Confidence = ConfidenceLow
	apply(t, e, det("N20", 0, -2.0, 113.0), low)

	changes := drain(t, e, loader)

	if len(changes.Outgoing) != 0 {
		t.Fatalf("low confidence formed a fire: %+v", changes.Outgoing)
	}
}

func TestRepeatedDetectionIsCountedOnce(t *testing.T) {
	e, loader := newEngine()
	d := det("N20", 0, -2.0, 113.0)
	apply(t, e, d, d)

	changes := drain(t, e, loader)

	if len(changes.Outgoing) != 0 {
		t.Fatalf("duplicate formed a fire: %+v", changes.Outgoing)
	}
}

func TestDetectionsTooFarApartAreNotLinked(t *testing.T) {
	e, loader := newEngine()
	apply(t, e, det("N20", 0, -2.0, 113.0), det("N21", 0, -2.0095, 113.0))

	changes := drain(t, e, loader)

	if len(changes.Outgoing) != 0 {
		t.Fatalf("1.06 km apart were linked")
	}
}

func TestDetectionsMoreThan360MinutesApartAreNotLinked(t *testing.T) {
	e, loader := newEngine()
	apply(t, e, det("N20", 0, -2.0, 113.0), det("N21", 361, -2.0, 113.0))

	changes := drain(t, e, loader)

	if len(changes.Outgoing) != 0 {
		t.Fatalf("361 minutes apart were linked")
	}
}

func TestLinkingIsTransitive(t *testing.T) {
	e, loader := newEngine()
	apply(t, e, det("N20", 0, -2.0, 113.0), det("N20", 1, -2.008, 113.0), det("N20", 2, -2.016, 113.0))

	changes := drain(t, e, loader)

	if len(changes.Outgoing) != 1 || decode(t, changes.Outgoing[0]).Attributes.DetectionCount != 3 {
		t.Fatalf("chain not one fire: %+v", changes.Outgoing)
	}
}

func TestFireIdentityStaysWhenFireGrows(t *testing.T) {
	e, loader := newEngine()
	apply(t, e, det("N20", 0, -2.0, 113.0), det("N21", 1, -2.004, 113.0))
	first := drain(t, e, loader).Outgoing[0]
	apply(t, e, det("N", 2, -2.008, 113.0))

	second := drain(t, e, loader).Outgoing[0]

	if first.HazardID != second.HazardID || decode(t, second).Attributes.DetectionCount != 3 {
		t.Fatalf("first %s second %s", first.HazardID, second.HazardID)
	}
}

func TestSameInputGivesSameIdentifier(t *testing.T) {
	inputs := []Detection{det("N20", 0, -2.0, 113.0), det("N21", 1, -2.004, 113.0)}
	a, la := newEngine()
	b, lb := newEngine()
	apply(t, a, inputs...)
	apply(t, b, inputs...)

	ida, idb := drain(t, a, la).Outgoing[0].HazardID, drain(t, b, lb).Outgoing[0].HazardID

	if ida != idb {
		t.Fatalf("%s != %s", ida, idb)
	}
}

func TestRetractLeavingOneDetectionShrinksTheSameFire(t *testing.T) {
	e, loader := newEngine()
	a, b := det("N20", 0, -2.0, 113.0), det("N21", 1, -2.004, 113.0)
	apply(t, e, a, b)
	first := drain(t, e, loader).Outgoing[0]
	_ = e.Retract(b.Key, Trigger{})

	second := drain(t, e, loader).Outgoing[0]

	event := decode(t, second)
	if second.HazardID != first.HazardID || event.Attributes.FireStatus != StatusShrunk || event.Attributes.DetectionCount != 1 {
		t.Fatalf("event %+v", event)
	}
}

func TestRetractingEveryDetectionMarksFireRetracted(t *testing.T) {
	e, loader := newEngine()
	a, b := det("N20", 0, -2.0, 113.0), det("N21", 1, -2.004, 113.0)
	apply(t, e, a, b)
	drain(t, e, loader)
	_ = e.Retract(a.Key, Trigger{})
	_ = e.Retract(b.Key, Trigger{})

	event := decode(t, drain(t, e, loader).Outgoing[0])

	if event.Attributes.FireStatus != StatusRetracted || event.AreaName != "Kalimantan Tengah" || event.Latitude != -2.002 {
		t.Fatalf("event %+v", event)
	}
}

func TestSplitKeepsIdentityOnOlderPart(t *testing.T) {
	e, loader := newEngine()
	bridge := det("N20", 10, -2.012, 113.0)
	apply(t, e, det("N20", 0, -2.0, 113.0), det("N21", 1, -2.006, 113.0), bridge,
		det("N20", 20, -2.018, 113.0), det("N21", 21, -2.024, 113.0))
	original := drain(t, e, loader).Outgoing[0].HazardID
	_ = e.Retract(bridge.Key, Trigger{})

	out := drain(t, e, loader).Outgoing

	if len(out) != 2 || out[0].HazardID != original || out[1].HazardID == original {
		t.Fatalf("outgoing %+v original %s", out, original)
	}
}

func TestBridgeMergesTwoFiresIntoTheOlder(t *testing.T) {
	e, loader := newEngine()
	apply(t, e, det("N20", 0, -2.0, 113.0), det("N21", 1, -2.006, 113.0))
	older := drain(t, e, loader).Outgoing[0].HazardID
	apply(t, e, det("N20", 20, -2.018, 113.0), det("N21", 21, -2.024, 113.0))
	younger := drain(t, e, loader).Outgoing[0]
	apply(t, e, det("N", 30, -2.012, 113.0))

	out := drain(t, e, loader).Outgoing

	merged := decode(t, out[1])
	if out[0].HazardID != older || out[1].HazardID != younger.HazardID || merged.Attributes.FireStatus != StatusMerged ||
		merged.Attributes.MergedInto != decode(t, out[0]).SourceRefID {
		t.Fatalf("outgoing %s / %+v", older, merged)
	}
}

func TestDetectionBehindWatermarkIsLateAndCounted(t *testing.T) {
	e, loader := newEngine()
	apply(t, e, det("N20", 0, -2.0, 113.0), det("N20", 1000, -5.0, 110.0), det("N21", 1000, -6.0, 111.0))
	drain(t, e, loader)
	apply(t, e, det("N20", 600, -2.004, 113.0))

	changes := drain(t, e, loader)

	if changes.LateDetections != 1 || len(changes.Outgoing) != 0 {
		t.Fatalf("changes %+v", changes)
	}
}

func TestDetectionWithinLatenessStillUpdatesFire(t *testing.T) {
	e, loader := newEngine()
	apply(t, e, det("N20", 0, -2.0, 113.0), det("N20", 300, -5.0, 110.0), det("N21", 300, -6.0, 111.0))
	drain(t, e, loader)
	apply(t, e, det("N20", 5, -2.004, 113.0))

	changes := drain(t, e, loader)

	if changes.LateDetections != 0 || len(changes.Outgoing) != 1 {
		t.Fatalf("changes %+v", changes)
	}
}

func TestRetractAfterGroupClosedStillUpdatesTheFire(t *testing.T) {
	e, loader := newEngine()
	a, b := det("N20", 0, -2.0, 113.0), det("N21", 1, -2.004, 113.0)
	apply(t, e, a, b, det("N20", 2000, -5.0, 110.0), det("N21", 2000, -6.0, 111.0))
	first := drain(t, e, loader).Outgoing[0]
	_ = e.Retract(a.Key, Trigger{})

	out := drain(t, e, loader).Outgoing

	if len(out) != 1 || out[0].HazardID != first.HazardID || decode(t, out[0]).Attributes.FireStatus != StatusShrunk {
		t.Fatalf("outgoing %+v", out)
	}
}

func TestFRPUpdateChangesTotalAndSeverity(t *testing.T) {
	e, loader := newEngine()
	a, b := det("N20", 0, -2.0, 113.0), det("N21", 1, -2.004, 113.0)
	apply(t, e, a, b)
	drain(t, e, loader)
	frp := int64(9900)
	_ = e.Update(a.Key, Change{FRPHundredths: &frp}, Trigger{})

	event := decode(t, drain(t, e, loader).Outgoing[0])

	if event.Attributes.TotalFRPMW != 100 || event.Severity != SeverityAwas {
		t.Fatalf("event %+v", event)
	}
}

func TestConfidenceUpdateToLowRemovesDetection(t *testing.T) {
	e, loader := newEngine()
	a, b := det("N20", 0, -2.0, 113.0), det("N21", 1, -2.004, 113.0)
	apply(t, e, a, b)
	drain(t, e, loader)
	low := ConfidenceLow
	_ = e.Update(a.Key, Change{Confidence: &low}, Trigger{})

	event := decode(t, drain(t, e, loader).Outgoing[0])

	if event.Attributes.FireStatus != StatusShrunk {
		t.Fatalf("event %+v", event)
	}
}

func TestUnchangedFireIsNotSentAgain(t *testing.T) {
	e, loader := newEngine()
	a, b := det("N20", 0, -2.0, 113.0), det("N21", 1, -2.004, 113.0)
	apply(t, e, a, b)
	drain(t, e, loader)
	same := int64(100)
	_ = e.Update(a.Key, Change{FRPHundredths: &same}, Trigger{})

	changes := drain(t, e, loader)

	if len(changes.Outgoing) != 0 {
		t.Fatalf("unchanged fire re-sent")
	}
}

func TestRestoredEngineContinuesWithSameIdentity(t *testing.T) {
	e, loader := newEngine()
	apply(t, e, det("N20", 0, -2.0, 113.0), det("N21", 1, -2.004, 113.0))
	changes := drain(t, e, loader)
	restored := NewEngine(Snapshot{Clock: &changes.Clock, NextGroup: changes.NextGroup, Groups: changes.Groups,
		Detections: changes.Detections}, loader, fixedArea("Kalimantan Tengah"))
	apply(t, restored, det("N", 2, -2.008, 113.0))

	out := drain(t, restored, loader).Outgoing

	if len(out) != 1 || out[0].HazardID != changes.Outgoing[0].HazardID || decode(t, out[0]).Attributes.DetectionCount != 3 {
		t.Fatalf("outgoing %+v", out)
	}
}
