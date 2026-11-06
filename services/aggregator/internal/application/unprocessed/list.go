package unprocessed

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/ingest"
	"sort"
)

// Page is one page of open rows across units.
type Page struct {
	Rows             []Row
	NextCursor       *string
	Partial          bool
	UnavailableUnits []string
}

// List returns open rows ascending by received_at, then message_id.
func (s Service) List(ctx context.Context, filter Filter) (Page, error) {
	if err := validate(&filter); err != nil {
		return Page{}, err
	}
	units := s.Store.ListPerUnit(ctx, filter)
	page := Page{UnavailableUnits: []string{}}
	var rows []Row
	for _, unit := range units {
		if unit.Err != nil {
			page.UnavailableUnits = append(page.UnavailableUnits, unit.Unit)
			continue
		}
		rows = append(rows, unit.Rows...)
	}
	if len(page.UnavailableUnits) == len(units) {
		return Page{}, ErrUnavailable
	}
	page.Partial = len(page.UnavailableUnits) > 0
	page.Rows, page.NextCursor = cut(rows, filter.Limit)
	return page, nil
}

func validate(filter *Filter) error {
	if filter.Status != "" && filter.Status != ingest.StatusRetrying && filter.Status != ingest.StatusParked {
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

func cut(rows []Row, limit int) ([]Row, *string) {
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].ReceivedAt.Equal(rows[j].ReceivedAt) {
			return rows[i].ReceivedAt.Before(rows[j].ReceivedAt)
		}
		return rows[i].MessageID < rows[j].MessageID
	})
	if len(rows) <= limit {
		return append([]Row{}, rows...), nil
	}
	last := rows[limit-1]
	cursor := EncodeCursor(Cursor{ReceivedAt: last.ReceivedAt, MessageID: last.MessageID})
	return rows[:limit], &cursor
}

// Payload returns the stored bytes of one row.
func (s Service) Payload(ctx context.Context, messageID string) (Row, error) {
	row, err := s.Store.Find(ctx, messageID)
	if errors.Is(err, ErrNotFound) {
		return Row{}, ErrNotFound
	}
	if err != nil {
		return Row{}, ErrUnavailable
	}
	return row, nil
}

// EncodeCursor makes the opaque next_cursor.
func EncodeCursor(cursor Cursor) string {
	payload, err := json.Marshal(cursor)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(payload)
}

// DecodeCursor reads a cursor made by EncodeCursor.
func DecodeCursor(raw string) (Cursor, error) {
	if len(raw) > 512 {
		return Cursor{}, ErrBadRequest
	}
	payload, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return Cursor{}, ErrBadRequest
	}
	var cursor Cursor
	if err = json.Unmarshal(payload, &cursor); err != nil || cursor.ReceivedAt.IsZero() || cursor.MessageID == "" {
		return Cursor{}, ErrBadRequest
	}
	return cursor, nil
}
