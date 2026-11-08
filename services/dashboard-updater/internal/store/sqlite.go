package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/dashboard-updater/internal/contract"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

type Store struct{ DB *sql.DB }

func Open(ctx context.Context, path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(absolute), 0700); err != nil {
		return nil, err
	}
	uriPath := filepath.ToSlash(absolute)
	if filepath.VolumeName(absolute) != "" {
		uriPath = "/" + uriPath
	}
	u := url.URL{Scheme: "file", Path: uriPath}
	q := u.Query()
	q.Add("_pragma", "busy_timeout(1000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(FULL)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS hazard_view(hazard_id TEXT PRIMARY KEY,version INTEGER NOT NULL,event_id TEXT NOT NULL,payload TEXT NOT NULL,updated_at TEXT NOT NULL);`+offsetsSchema)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

const applySQL = `INSERT INTO hazard_view(hazard_id,version,event_id,payload,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(hazard_id) DO UPDATE SET version=excluded.version,event_id=excluded.event_id,payload=excluded.payload,updated_at=excluded.updated_at WHERE excluded.version>hazard_view.version`

const offsetsSchema = `CREATE TABLE IF NOT EXISTS consumer_offsets(topic TEXT NOT NULL,partition INTEGER NOT NULL,next_offset INTEGER NOT NULL,PRIMARY KEY(topic,partition))`

const saveOffsetSQL = `INSERT INTO consumer_offsets(topic,partition,next_offset) VALUES(?,?,?) ON CONFLICT(topic,partition) DO UPDATE SET next_offset=excluded.next_offset`

// Apply stores the event and the next offset in one transaction. An empty file then
// means "read from the start", never "skip what was committed to Kafka".
func (s *Store) Apply(ctx context.Context, e contract.Event, at contract.Position) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, applySQL, e.HazardID, e.Version, e.EventID, string(e.Raw), time.Now().UTC().Format(time.RFC3339Nano))
	if err == nil {
		_, err = tx.ExecContext(ctx, saveOffsetSQL, at.Topic, at.Partition, at.Offset+1)
	}
	if err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// SaveOffset stores the next offset for a record that changed nothing, such as one sent
// to the DLQ, so a restart does not read it again.
func (s *Store) SaveOffset(ctx context.Context, at contract.Position) error {
	_, err := s.DB.ExecContext(ctx, saveOffsetSQL, at.Topic, at.Partition, at.Offset+1)
	return err
}

// NextOffsets returns the stored next offset of every partition of topic.
func (s *Store) NextOffsets(ctx context.Context, topic string) (map[int32]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT partition,next_offset FROM consumer_offsets WHERE topic=?`, topic)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	offsets := map[int32]int64{}
	for rows.Next() {
		var partition int32
		var next int64
		if err = rows.Scan(&partition, &next); err != nil {
			return nil, err
		}
		offsets[partition] = next
	}
	return offsets, rows.Err()
}

func (s *Store) List(ctx context.Context, after string, limit int) ([]json.RawMessage, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT payload FROM hazard_view WHERE hazard_id>? ORDER BY hazard_id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []json.RawMessage{}
	bytes := 0
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		result = append(result, json.RawMessage(raw))
		bytes += len(raw)
		if bytes > 7<<20 {
			break
		}
	}
	return result, rows.Err()
}
func (s *Store) Ping(ctx context.Context) error { return s.DB.PingContext(ctx) }
func (s *Store) Close() error                   { return s.DB.Close() }
