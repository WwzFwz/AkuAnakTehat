package canonicalize

import (
	"encoding/json"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"fmt"
)

// canonicalSources are the producers allowed to send ready-made HazardEvents.
var canonicalSources = map[string]bool{hazard.SourceSatelit: true, hazard.SourceSensorPantai: true}

// DecodeCanonical validates a HazardEvent sent by fire-processor or sensor-adapter.
// ingested_at is ignored because only the storage owner may assign it.
func DecodeCanonical(body []byte) Item {
	item := Item{Raw: body}
	if err := CheckReadable(body); err != nil {
		item.Err = err
		return item
	}
	values := map[string]json.RawMessage{}
	if json.Unmarshal(body, &values) != nil || values == nil {
		item.Err = fmt.Errorf("%w: HazardEvent harus berupa object", ErrSchemaIncompatible)
		return item
	}
	event, err := readCanonical(&fieldReader{values: values})
	item.HazardID, item.RefID = event.ID, event.SourceRefID
	if err == nil {
		err = checkCanonical(event)
	}
	item.Canonical, item.Err = &event, err
	return item
}

func readCanonical(f *fieldReader) (hazard.Event, error) {
	e := hazard.Event{ID: f.text("hazard_id"), Source: f.text("source"), SourceRefID: f.text("source_ref_id")}
	e.Type = f.text("hazard_type")
	e.Severity = f.text("severity")
	e.Area = f.text("area_name")
	e.Latitude = f.number("latitude")
	e.Longitude = f.number("longitude")
	e.OccurredAt = f.stamp("occurred_at")
	e.Attributes = f.object("attributes")
	delete(f.values, "ingested_at")
	if _, err := hazard.ContentHash(e); err != nil && f.err == nil {
		f.fail(fmt.Errorf("%w: attributes di luar rentang yang dapat disimpan", ErrInvalidValue))
	}
	return e, f.err
}

func checkCanonical(e hazard.Event) error {
	switch {
	case !canonicalSources[e.Source]:
		return fmt.Errorf("%w: source '%s' tidak boleh mengirim HazardEvent kanonik", ErrInvalidValue, e.Source)
	case e.Type != hazard.TypeOf(e.Source):
		return fmt.Errorf("%w: hazard_type '%s' tidak sesuai source '%s'", ErrInvalidValue, e.Type, e.Source)
	case !hazard.IsSeverity(e.Severity):
		return fmt.Errorf("%w: severity '%s' tidak dikenal", ErrInvalidValue, e.Severity)
	case e.SourceRefID == "" || e.Area == "":
		return fmt.Errorf("%w: source_ref_id dan area_name tidak boleh kosong", ErrInvalidValue)
	case !validCoordinate(e.Latitude, e.Longitude):
		return fmt.Errorf("%w: koordinat di luar rentang", ErrInvalidValue)
	case e.ID != hazard.NewHazardID(e.Source, e.SourceRefID):
		return ErrHazardIDMismatch
	}
	return nil
}
