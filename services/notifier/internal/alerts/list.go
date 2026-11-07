package alerts

import (
	"context"
	"database/sql"
	"time"
)

// Delivery is an alert with its receipt summary, for reconciliation.
type Delivery struct {
	Alert
	FirstReceiptAt *time.Time `json:"first_receipt_at"`
	Receipts       int        `json:"receipts"`
}

// List pages through every alert by id.
func (s *Store) List(ctx context.Context, after int64, limit int) ([]Delivery, error) {
	rows, err := s.db.QueryContext(ctx, listSQL, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Delivery{}
	for rows.Next() {
		var first sql.NullString
		var d Delivery
		if d.Alert, err = scanAlert(rows, &first, &d.Receipts); err != nil {
			return nil, err
		}
		if first.Valid {
			at, _ := time.Parse(time.RFC3339Nano, first.String)
			d.FirstReceiptAt = &at
		}
		list = append(list, d)
	}
	return list, rows.Err()
}
