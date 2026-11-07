package fire

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"sort"
	"time"
)

// Canonical values of docs/api/hazard-event.md.
const (
	SourceSatelit    = "SATELIT"
	TypeWildfire     = "WILDFIRE"
	SeverityWaspada  = "WASPADA"
	SeveritySiaga    = "SIAGA"
	SeverityAwas     = "AWAS"
	StatusActive     = "active"
	StatusShrunk     = "shrunk"
	StatusRetracted  = "retracted"
	StatusMerged     = "merged"
	hazardNamespace  = "e6173a9d-6905-5b06-bdfe-648577b84338"
	coordinateDigits = 1e5
)

// HazardID is UUIDv5(namespace, "SATELIT|"+ref), the same formula as the Aggregator.
func HazardID(ref string) string {
	namespace, _ := hex.DecodeString(stripDashes(hazardNamespace))
	hash := sha1.New()
	hash.Write(namespace)
	hash.Write([]byte(SourceSatelit + "|" + ref))
	sum := hash.Sum(nil)[:16]
	sum[6] = (sum[6] & 0x0f) | 0x50
	sum[8] = (sum[8] & 0x3f) | 0x80
	text := hex.EncodeToString(sum)
	return text[0:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:32]
}

func stripDashes(uuid string) string {
	out := make([]byte, 0, 32)
	for i := 0; i < len(uuid); i++ {
		if uuid[i] != '-' {
			out = append(out, uuid[i])
		}
	}
	return string(out)
}

// hazardEvent is the canonical message without ingested_at; field order follows the
// contract so the bytes are stable.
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
	DetectionCount int      `json:"detection_count"`
	Satellites     []string `json:"satellites"`
	MaxConfidence  string   `json:"max_confidence"`
	TotalFRPMW     float64  `json:"total_frp_mw"`
	DetectionKeys  []string `json:"detection_keys"`
	FireStatus     string   `json:"fire_status"`
	MergedInto     string   `json:"merged_into,omitempty"`
}

// buildPayload renders the fire. A fire with no members left keeps its last place
// and time, so the event still says where the withdrawn fire was.
func buildPayload(g *Group, areas Areas) ([]byte, string, error) {
	event, err := baseEvent(g)
	if err != nil {
		return nil, "", err
	}
	if len(g.Members) > 0 {
		// Members are summed in key order: float addition depends on order, and map
		// order would let the rounded centre differ between two runs of the same data.
		describeMembers(&event, sortedByKey(members(g)), areas)
	}
	event.Attributes.FireStatus = fireStatus(g)
	event.Attributes.MergedInto = g.MergedInto
	payload, err := json.Marshal(event)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(payload)
	return payload, hex.EncodeToString(sum[:]), nil
}

func baseEvent(g *Group) (hazardEvent, error) {
	event := hazardEvent{}
	if len(g.Members) == 0 && len(g.LastPayload) > 0 {
		if err := json.Unmarshal(g.LastPayload, &event); err != nil {
			return event, err
		}
	}
	event.HazardID, event.Source, event.SourceRefID, event.HazardType = HazardID(g.Ref), SourceSatelit, g.Ref, TypeWildfire
	event.Severity = SeverityWaspada
	event.Attributes = attributes{Satellites: []string{}, DetectionKeys: []string{}, MaxConfidence: event.Attributes.MaxConfidence}
	return event, nil
}

func describeMembers(event *hazardEvent, list []*Detection, areas Areas) {
	var latSum, lonSum float64
	var frp int64
	earliest := list[0].Minute
	satellites := map[string]bool{}
	best := ""
	for _, d := range list {
		latSum, lonSum, frp = latSum+d.Latitude, lonSum+d.Longitude, frp+d.FRPHundredths
		earliest = min(earliest, d.Minute)
		satellites[d.Satellite] = true
		if confidenceRank(d.Confidence) > confidenceRank(best) {
			best = d.Confidence
		}
	}
	count := float64(len(list))
	event.Latitude, event.Longitude = round5(latSum/count), round5(lonSum/count)
	event.AreaName = areas.Nearest(event.Latitude, event.Longitude)
	event.OccurredAt = time.Unix(earliest*60, 0).UTC().Format(time.RFC3339)
	event.Severity = Severity(len(list), frp)
	event.Attributes.DetectionCount, event.Attributes.MaxConfidence = len(list), best
	event.Attributes.TotalFRPMW = float64(frp) / 100
	event.Attributes.Satellites = sortedSet(satellites)
	event.Attributes.DetectionKeys = keysOf(list)
}

// Severity follows the mapping rule; FRP is compared in hundredths of a MW so the
// thresholds are exact.
func Severity(count int, frpHundredths int64) string {
	switch {
	case count >= 20 || frpHundredths >= 10000:
		return SeverityAwas
	case count >= 6 || frpHundredths >= 3000:
		return SeveritySiaga
	}
	return SeverityWaspada
}

func fireStatus(g *Group) string {
	switch {
	case g.MergedInto != "":
		return StatusMerged
	case len(g.Members) >= 2:
		return StatusActive
	case len(g.Members) == 1:
		return StatusShrunk
	}
	return StatusRetracted
}

func round5(value float64) float64 { return math.Round(value*coordinateDigits) / coordinateDigits }

func sortedSet(set map[string]bool) []string {
	list := make([]string, 0, len(set))
	for item := range set {
		list = append(list, item)
	}
	sort.Strings(list)
	return list
}

func keysOf(list []*Detection) []string {
	keys := make([]string, len(list))
	for i, d := range list {
		keys[i] = d.Key
	}
	sort.Strings(keys)
	return keys
}
