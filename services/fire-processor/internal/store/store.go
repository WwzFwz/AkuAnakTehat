// Package store keeps fire state, the Kafka offset, and the outbox in one SQLite file
// owned by fire-processor alone.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	_ "modernc.org/sqlite"

	"example.com/akuanaktehat/fire-processor/internal/fire"
	"example.com/akuanaktehat/fire-processor/internal/processor"
)

// Store is safe for one processor goroutine and one publisher goroutine: SQLite
// serialises them through a single connection.
type Store struct {
	db      *sql.DB
	timeout time.Duration
}

// Open creates the file and schema when missing.
func Open(ctx context.Context, path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(absolute), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn(absolute))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, schemaSQL); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, timeout: 10 * time.Second}, nil
}

func dsn(absolute string) string {
	uriPath := filepath.ToSlash(absolute)
	if filepath.VolumeName(absolute) != "" {
		uriPath = "/" + uriPath
	}
	u := url.URL{Scheme: "file", Path: uriPath}
	q := u.Query()
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(FULL)")
	u.RawQuery = q.Encode()
	return u.String()
}

// Close releases the file.
func (s *Store) Close() error { return s.db.Close() }

// Ping reports whether SQLite answers, for /ready.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// Save stores a batch atomically: state, outbox, offset, and clock commit together,
// so a crash leaves either the whole batch or none of it.
func (s *Store) Save(ctx context.Context, commit processor.Batch) error {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err = writeBatch(ctx, tx, commit); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

func writeBatch(ctx context.Context, tx *sql.Tx, commit processor.Batch) error {
	c := commit.Changes
	steps := []func() error{
		func() error { return writeDetections(ctx, tx, c.Detections) },
		func() error { return writeGroups(ctx, tx, c.Groups, c.DroppedGroups) },
		func() error { return writeOutbox(ctx, tx, c.Outgoing) },
		func() error { return writeMeta(ctx, tx, commit) },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func writeDetections(ctx context.Context, tx *sql.Tx, detections []fire.Detection) error {
	for _, d := range detections {
		_, err := tx.ExecContext(ctx, upsertDetectionSQL, d.Key, d.Satellite, d.Minute, d.Latitude, d.Longitude,
			d.Confidence, d.FRPHundredths, string(d.Status), d.Group)
		if err != nil {
			return err
		}
	}
	return nil
}

func writeGroups(ctx context.Context, tx *sql.Tx, groups []fire.GroupRecord, dropped []int64) error {
	for _, g := range groups {
		_, err := tx.ExecContext(ctx, upsertGroupSQL, g.ID, nullable(g.Ref), g.MinMinute, g.MaxMinute, g.Size, g.Closed,
			g.Revision, g.LastHash, g.LastPayload, g.MergedInto, g.FireStatus)
		if err != nil {
			return err
		}
	}
	for _, id := range dropped {
		if _, err := tx.ExecContext(ctx, deleteGroupSQL, id); err != nil {
			return err
		}
	}
	return nil
}

func writeOutbox(ctx context.Context, tx *sql.Tx, outgoing []fire.Outgoing) error {
	for _, o := range outgoing {
		received := o.Trigger.ReceivedAt.UTC().Format(time.RFC3339Nano)
		_, err := tx.ExecContext(ctx, insertOutboxSQL, o.HazardID, o.MessageID, o.Payload, received,
			o.Trigger.CorrelationID, o.Trigger.TraceParent)
		if err != nil {
			return err
		}
	}
	return nil
}

func writeMeta(ctx context.Context, tx *sql.Tx, commit processor.Batch) error {
	clock, err := json.Marshal(commit.Changes.Clock)
	if err != nil {
		return err
	}
	values := map[string]string{
		metaKafkaOffset: strconv.FormatInt(commit.Position.KafkaOffset, 10),
		metaFeedOffset:  strconv.FormatInt(commit.Position.FeedOffset, 10),
		metaNextGroup:   strconv.FormatInt(commit.Changes.NextGroup, 10),
		metaClock:       string(clock),
	}
	for key, value := range values {
		if _, err = tx.ExecContext(ctx, upsertMetaSQL, key, value); err != nil {
			return err
		}
	}
	return nil
}

func nullable(text string) any {
	if text == "" {
		return nil
	}
	return text
}
