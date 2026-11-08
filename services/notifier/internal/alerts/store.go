// Package alerts keeps the alerts sent to Tim Lapangan and their receipts. An alert
// is resent until a receipt arrives, so a receipt is the proof of delivery.
package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Paths of an alert, also the path label of the delivery metrics.
const (
	PathCritical = "critical"
	PathRegular  = "regular"
)

// Alert is one notification for Tim Lapangan.
type Alert struct {
	ID         int64           `json:"alert_id"`
	HazardID   string          `json:"hazard_id"`
	Severity   string          `json:"severity"`
	Path       string          `json:"path"`
	ReceivedAt time.Time       `json:"received_at"`
	CreatedAt  time.Time       `json:"created_at"`
	Hazard     json.RawMessage `json:"hazard"`
}

const schemaSQL = `
CREATE TABLE IF NOT EXISTS alerts(
  seq INTEGER PRIMARY KEY AUTOINCREMENT, hazard_id TEXT NOT NULL, severity TEXT NOT NULL, path TEXT NOT NULL,
  payload BLOB NOT NULL, received_at TEXT NOT NULL, created_at TEXT NOT NULL, UNIQUE(hazard_id, severity));
CREATE TABLE IF NOT EXISTS receipts(
  seq INTEGER NOT NULL, device_id TEXT NOT NULL, client_id TEXT NOT NULL, receipt_at TEXT NOT NULL,
  PRIMARY KEY(seq, device_id));`

const (
	insertAlertSQL = `INSERT INTO alerts(hazard_id,severity,path,payload,received_at,created_at) VALUES(?,?,?,?,?,?)
ON CONFLICT(hazard_id,severity) DO NOTHING`
	alertColumns = `a.seq,a.hazard_id,a.severity,a.path,a.payload,a.received_at,a.created_at`
	pendingSQL   = `SELECT ` + alertColumns + ` FROM alerts a WHERE julianday(a.received_at)>=julianday(?) AND NOT EXISTS(
SELECT 1 FROM receipts r WHERE r.seq=a.seq AND r.device_id=?)
ORDER BY CASE a.path WHEN 'critical' THEN 0 ELSE 1 END, a.seq LIMIT ?`
	selectAlertSQL   = `SELECT ` + alertColumns + ` FROM alerts a WHERE a.seq=?`
	insertReceiptSQL = `INSERT INTO receipts(seq,device_id,client_id,receipt_at) VALUES(?,?,?,?) ON CONFLICT DO NOTHING`
	countReceiptsSQL = `SELECT count(*) FROM receipts WHERE seq=?`
	unreceiptedSQL   = `SELECT count(*) FROM alerts a WHERE NOT EXISTS(SELECT 1 FROM receipts r WHERE r.seq=a.seq)`
	listSQL          = `SELECT ` + alertColumns + `, (SELECT min(receipt_at) FROM receipts r WHERE r.seq=a.seq),
(SELECT count(*) FROM receipts r WHERE r.seq=a.seq) FROM alerts a WHERE a.seq>? ORDER BY a.seq LIMIT ?`
)

// ErrNotFound means no alert has that id.
var ErrNotFound = errors.New("alert not found")

// Store uses the Notifier SQLite database; one writer at a time through database/sql.
type Store struct{ db *sql.DB }

// Open creates the tables on an existing database handle.
func Open(ctx context.Context, db *sql.DB) (*Store, error) {
	if _, err := db.ExecContext(ctx, schemaSQL); err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

// Add stores an alert once per hazard and severity. inserted is false for a repeat,
// for example the same COASTAL event arriving again on the regular path.
func (s *Store) Add(ctx context.Context, a Alert) (Alert, bool, error) {
	result, err := s.db.ExecContext(ctx, insertAlertSQL, a.HazardID, a.Severity, a.Path, []byte(a.Hazard),
		stamp(a.ReceivedAt), stamp(a.CreatedAt))
	if err != nil {
		return a, false, err
	}
	rows, err := result.RowsAffected()
	if err != nil || rows == 0 {
		return a, false, err
	}
	a.ID, err = result.LastInsertId()
	return a, err == nil, err
}

// Pending lists alerts received since since that device has not receipted yet.
// Critical alerts come first, so a backlog of regular alerts never delays them.
func (s *Store) Pending(ctx context.Context, device string, since time.Time, limit int) ([]Alert, error) {
	rows, err := s.db.QueryContext(ctx, pendingSQL, stamp(since), device, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Alert
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

// Receipt records that a device received an alert. first is true for the first
// receipt of the alert from any device, which is when delivery is measured.
func (s *Store) Receipt(ctx context.Context, id int64, device, client string) (Alert, bool, error) {
	a, err := scanAlert(s.db.QueryRowContext(ctx, selectAlertSQL, id))
	if errors.Is(err, sql.ErrNoRows) {
		return a, false, ErrNotFound
	}
	if err != nil {
		return a, false, err
	}
	result, err := s.db.ExecContext(ctx, insertReceiptSQL, id, device, client, stamp(time.Now()))
	if err != nil {
		return a, false, err
	}
	added, _ := result.RowsAffected()
	var total int
	err = s.db.QueryRowContext(ctx, countReceiptsSQL, id).Scan(&total)
	return a, added == 1 && total == 1, err
}

// Unreceipted counts alerts no device has confirmed.
func (s *Store) Unreceipted(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, unreceiptedSQL).Scan(&n)
	return n, err
}

type scanner interface{ Scan(...any) error }

func scanAlert(row scanner, extra ...any) (Alert, error) {
	var a Alert
	var payload []byte
	var received, created string
	if err := row.Scan(append([]any{&a.ID, &a.HazardID, &a.Severity, &a.Path, &payload, &received, &created}, extra...)...); err != nil {
		return a, err
	}
	a.Hazard = payload
	a.ReceivedAt, _ = time.Parse(time.RFC3339Nano, received)
	a.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return a, nil
}

func stamp(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }
