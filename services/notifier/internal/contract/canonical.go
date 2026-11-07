package contract

import (
	"encoding/json"
	"time"
)

// Canonical is a HazardEvent from bnpb.coastal.critical.v1: the canonical message of
// sensor-adapter, without envelope and without ingested_at.
type Canonical struct {
	HazardID   string          `json:"hazard_id"`
	Source     string          `json:"source"`
	Type       string          `json:"hazard_type"`
	Severity   string          `json:"severity"`
	Area       string          `json:"area_name"`
	OccurredAt time.Time       `json:"occurred_at"`
	Raw        json.RawMessage `json:"-"`
}

// DecodeCanonical checks a critical message. Only SENSOR_PANTAI may use this path,
// and the record key must equal the hazard_id.
func DecodeCanonical(key, raw []byte) (Canonical, error) {
	var c Canonical
	if len(raw) > 4<<20 || json.Unmarshal(raw, &c) != nil {
		return c, ErrInvalid
	}
	if c.Source != "SENSOR_PANTAI" || hazardTypes[c.Source] != c.Type || !uuid.MatchString(c.HazardID) ||
		string(key) != c.HazardID || c.Area == "" || c.OccurredAt.IsZero() {
		return c, ErrInvalid
	}
	switch c.Severity {
	case "NORMAL", "WASPADA", "SIAGA", "AWAS":
	default:
		return c, ErrInvalid
	}
	c.Raw = append(json.RawMessage(nil), raw...)
	return c, nil
}
