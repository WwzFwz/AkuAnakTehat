package canonicalize

import (
	"bytes"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"example.com/akuanaktehat/aggregator/internal/domain/tsunami"
	"fmt"
	"sort"
	"time"
)

const (
	SeismicEndpoint  = "bmkg.seismic-events"
	WarningEndpoint  = "bmkg.tsunami-warnings"
	VolcanicEndpoint = "pvmbg.volcanic-reports"
)

// ErrUnknownEndpoint means the caller asked for a decoder that does not exist.
var ErrUnknownEndpoint = errors.New("unknown endpoint")

type SeismicInput struct {
	ID                                    string
	Magnitude, Depth, Latitude, Longitude float64
	Area                                  string
	OccurredAt                            time.Time
	Potential                             bool
	Extra                                 map[string]json.RawMessage
}

type VolcanicInput struct {
	ID, VolcanoID, Alert string
	Eruptions            int
	Ash                  float64
	ReportedAt           time.Time
	Extra                map[string]json.RawMessage
}

type Volcano struct {
	Name      string  `json:"name"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// Item is one record of a source response. Err holds the reason it cannot be
// applied; HazardID and RefID are filled whenever the identifying field is readable.
type Item struct {
	Index     int
	Raw       json.RawMessage
	HazardID  string
	RefID     string
	Seismic   *SeismicInput
	Warning   *tsunami.Warning
	Volcanic  *VolcanicInput
	Canonical *hazard.Event
	Err       error
	Unknown   []string
}

func Source(endpoint string) string {
	switch endpoint {
	case SeismicEndpoint, WarningEndpoint:
		return hazard.SourceBMKG
	case VolcanicEndpoint:
		return hazard.SourcePVMBG
	}
	return ""
}

// Decode splits a response into records. A returned error rejects the whole body;
// problems with single records stay on the Item so the other records still apply.
func Decode(endpoint string, body []byte, adaptations Adaptations) ([]Item, error) {
	decodeRecord, ok := recordDecoders[endpoint]
	if !ok {
		return nil, ErrUnknownEndpoint
	}
	if err := CheckReadable(body); err != nil {
		return nil, err
	}
	if trimmed := bytes.TrimSpace(body); trimmed[0] != '[' {
		return nil, fmt.Errorf("%w: akar respons harus array JSON", ErrMalformed)
	}
	var raws []json.RawMessage
	if err := json.Unmarshal(body, &raws); err != nil {
		return nil, ErrMalformed
	}
	items := make([]Item, len(raws))
	for i, raw := range raws {
		items[i] = decodeItem(i, raw, recordContext{endpoint, decodeRecord, adaptations})
	}
	return items, nil
}

// DecodeRecord decodes one record of endpoint that arrived on its own, such as a
// historical catalog row or a single record being reprocessed.
func DecodeRecord(endpoint string, body []byte, adaptations Adaptations) Item {
	decodeRecord, ok := recordDecoders[endpoint]
	if !ok {
		return Item{Raw: body, Err: ErrUnknownEndpoint}
	}
	if err := CheckReadable(body); err != nil {
		return Item{Raw: body, Err: err}
	}
	return decodeItem(0, body, recordContext{endpoint, decodeRecord, adaptations})
}

type recordDecoder func(item *Item, fields *fieldReader)

var recordDecoders = map[string]recordDecoder{
	SeismicEndpoint:  decodeSeismic,
	WarningEndpoint:  decodeWarning,
	VolcanicEndpoint: decodeVolcanic,
}

// recordContext is what decoding one record of an endpoint needs.
type recordContext struct {
	endpoint    string
	decode      recordDecoder
	adaptations Adaptations
}

func decodeItem(index int, raw json.RawMessage, record recordContext) Item {
	item := Item{Index: index, Raw: raw}
	values := map[string]json.RawMessage{}
	if json.Unmarshal(raw, &values) != nil || values == nil {
		item.Err = fmt.Errorf("%w: record harus berupa object", ErrSchemaIncompatible)
		return item
	}
	record.adaptations.apply(record.endpoint, values)
	if _, err := hazard.ContentHash(hazard.Event{Attributes: values}); err != nil {
		item.Err = fmt.Errorf("%w: nilai di luar rentang yang dapat disimpan", ErrInvalidValue)
		return item
	}
	fields := &fieldReader{values: values}
	record.decode(&item, fields)
	item.Err = fields.err
	item.Unknown = sortedKeys(fields.values)
	return item
}

func decodeSeismic(item *Item, f *fieldReader) {
	s := &SeismicInput{ID: f.text("event_id")}
	item.identify(hazard.SourceBMKG, s.ID, s.ID)
	s.Magnitude = f.number("magnitude")
	s.Depth = f.number("depth_km")
	s.Latitude = f.number("epicenter_lat")
	s.Longitude = f.number("epicenter_lon")
	s.Area = f.text("region_name")
	s.OccurredAt = f.stamp("occurred_at")
	s.Potential = f.boolean("potential_tsunami")
	f.require(s.ID != "" && s.Area != "", "event_id dan region_name tidak boleh kosong")
	f.require(s.Magnitude >= 0 && s.Magnitude <= 10, "magnitude di luar rentang 0 sampai 10")
	f.require(s.Depth >= 0, "depth_km tidak boleh negatif")
	f.require(validCoordinate(s.Latitude, s.Longitude), "koordinat episenter di luar rentang")
	s.Extra = f.values
	item.Seismic = s
}

func decodeWarning(item *Item, f *fieldReader) {
	w := &tsunami.Warning{ID: f.text("warning_id")}
	w.RelatedID = f.text("related_event_id")
	item.identify(hazard.SourceBMKG, w.RelatedID, w.ID)
	w.Threat = f.text("threat_level")
	w.Zones = f.texts("affected_zones")
	w.Arrival = f.stamp("estimated_arrival")
	f.require(w.ID != "" && w.RelatedID != "", "warning_id dan related_event_id tidak boleh kosong")
	f.require(len(w.Zones) > 0, "affected_zones tidak boleh kosong")
	f.require(tsunami.Rank(tsunami.Severity(w.Threat)) >= 2, "threat_level harus Waspada, Siaga, atau Awas")
	w.Extra = f.values
	item.Warning = w
}

func decodeVolcanic(item *Item, f *fieldReader) {
	v := &VolcanicInput{ID: f.text("report_id")}
	item.identify(hazard.SourcePVMBG, v.ID, v.ID)
	v.VolcanoID = f.text("volcano_id")
	v.Alert = f.text("alert_level")
	v.Eruptions = f.integer("eruption_count_24h")
	v.Ash = f.number("ash_column_height_m")
	v.ReportedAt = f.stamp("reported_at")
	f.require(v.ID != "" && v.VolcanoID != "", "report_id dan volcano_id tidak boleh kosong")
	f.require(v.Eruptions >= 0 && v.Ash >= 0, "eruption_count_24h dan ash_column_height_m tidak boleh negatif")
	f.require(tsunami.Severity(v.Alert) != "", "alert_level tidak dikenal")
	v.Extra = f.values
	item.Volcanic = v
}

func (i *Item) identify(source, hazardRef, refID string) {
	if hazardRef != "" {
		i.HazardID = hazard.NewHazardID(source, hazardRef)
	}
	i.RefID = refID
}

func validCoordinate(latitude, longitude float64) bool {
	return latitude >= -90 && latitude <= 90 && longitude >= -180 && longitude <= 180
}

func sortedKeys(values map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
