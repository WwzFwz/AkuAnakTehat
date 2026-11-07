package audit

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"sort"
	"strings"
	"time"
)

const (
	DefaultLimit = 100
	MaxLimit     = 1000
)

var (
	ErrBadRequest  = errors.New("bad_request")
	ErrNotFound    = errors.New("not_found")
	ErrUnavailable = errors.New("unavailable")
)

// Completeness is the partial marker shared by the Audit API answers.
type Completeness struct {
	Partial          bool     `json:"partial"`
	UnavailableUnits []string `json:"unavailable_units"`
}

type EventPage struct {
	Items      []hazard.Event `json:"items"`
	NextCursor *string        `json:"next_cursor"`
	Completeness
}

type ChecksumReport struct {
	Source    string    `json:"source"`
	Count     int       `json:"count"`
	Checksum  string    `json:"checksum"`
	Algorithm string    `json:"algorithm"`
	AsOf      time.Time `json:"as_of"`
	Completeness
}

type LocationReport struct {
	HazardID  string `json:"hazard_id"`
	Locations []Copy `json:"locations"`
	Partial   bool   `json:"partial"`
}

type Service struct {
	Store    Store
	Topology Topology
}

// Events returns HazardEvents ascending by ingested_at, then hazard_id.
func (s Service) Events(ctx context.Context, filter EventFilter) (EventPage, error) {
	if err := validateEventFilter(&filter); err != nil {
		return EventPage{}, err
	}
	units := s.Store.EventsPerUnit(ctx, filter)
	completeness := completenessOf(units, func(u UnitEvents) (string, error) { return u.Unit, u.Err })
	if len(completeness.UnavailableUnits) == len(units) {
		return EventPage{}, ErrUnavailable
	}
	merged := mergeOldest(units)
	page := EventPage{Items: merged, Completeness: completeness}
	if len(merged) > filter.Limit {
		page.Items = merged[:filter.Limit]
		last := page.Items[len(page.Items)-1]
		cursor := EncodeCursor(Cursor{IngestedAt: last.IngestedAt, HazardID: last.ID})
		page.NextCursor = &cursor
	}
	if page.Items == nil {
		page.Items = []hazard.Event{}
	}
	return page, nil
}

func validateEventFilter(filter *EventFilter) error {
	if filter.Source != "" && !hazard.IsSource(filter.Source) {
		return ErrBadRequest
	}
	if filter.Limit == 0 {
		filter.Limit = DefaultLimit
	}
	if filter.Limit < 1 || filter.Limit > MaxLimit {
		return ErrBadRequest
	}
	return nil
}

func mergeOldest(units []UnitEvents) []hazard.Event {
	var all []hazard.Event
	for _, unit := range units {
		if unit.Err == nil {
			all = append(all, unit.Events...)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].IngestedAt.Equal(all[j].IngestedAt) {
			return all[i].IngestedAt.Before(all[j].IngestedAt)
		}
		return all[i].ID < all[j].ID
	})
	return all
}

// Checksum hashes every source_ref_id of a source in byte order, joined by newlines.
func (s Service) Checksum(ctx context.Context, source string) (ChecksumReport, error) {
	if !hazard.IsSource(source) {
		return ChecksumReport{}, ErrBadRequest
	}
	units := s.Store.RefIDsPerUnit(ctx, source)
	completeness := completenessOf(units, func(u UnitRefIDs) (string, error) { return u.Unit, u.Err })
	if len(completeness.UnavailableUnits) == len(units) {
		return ChecksumReport{}, ErrUnavailable
	}
	var refs []string
	for _, unit := range units {
		refs = append(refs, unit.RefIDs...)
	}
	sum, count := ChecksumOf(refs)
	asOf := time.Now().UTC().Truncate(time.Second)
	return ChecksumReport{Source: source, Count: count, Checksum: sum, Algorithm: "sha256", AsOf: asOf, Completeness: completeness}, nil
}

// ChecksumOf follows Appendix A. Go compares strings byte by byte, which is the
// required order; a PostgreSQL ORDER BY would follow the collation instead.
func ChecksumOf(refs []string) (string, int) {
	sorted := append([]string(nil), refs...)
	sort.Strings(sorted)
	sum := sha256.Sum256([]byte(strings.Join(sorted, "\n")))
	return hex.EncodeToString(sum[:]), len(sorted)
}

// Location lists where the copies of a hazard live.
func (s Service) Location(ctx context.Context, hazardID string) (LocationReport, error) {
	if hazardID == "" {
		return LocationReport{}, ErrBadRequest
	}
	unit, presence := s.Store.OwnerOf(ctx, hazardID)
	if presence == Absent {
		return LocationReport{}, ErrNotFound
	}
	copies, complete, err := s.Topology.Copies(ctx, unit)
	report := LocationReport{HazardID: hazardID, Locations: copies, Partial: presence == Unknown || !complete || err != nil}
	if report.Locations == nil {
		report.Locations = []Copy{}
	}
	return report, nil
}

func completenessOf[T any](units []T, describe func(T) (string, error)) Completeness {
	completeness := Completeness{UnavailableUnits: []string{}}
	for _, unit := range units {
		if name, err := describe(unit); err != nil {
			completeness.UnavailableUnits = append(completeness.UnavailableUnits, name)
		}
	}
	completeness.Partial = len(completeness.UnavailableUnits) > 0
	return completeness
}

// EncodeCursor makes the opaque next_cursor.
func EncodeCursor(cursor Cursor) string {
	payload, err := json.Marshal(cursor)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(payload)
}

// DecodeCursor reads a next_cursor, rejecting anything this service did not produce.
func DecodeCursor(raw string) (Cursor, error) {
	if len(raw) > 512 {
		return Cursor{}, ErrBadRequest
	}
	payload, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return Cursor{}, ErrBadRequest
	}
	var cursor Cursor
	if err = json.Unmarshal(payload, &cursor); err != nil || cursor.IngestedAt.IsZero() || len(cursor.HazardID) != 36 {
		return Cursor{}, ErrBadRequest
	}
	return cursor, nil
}
