package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"example.com/akuanaktehat/fire-processor/internal/fire"
	"example.com/akuanaktehat/fire-processor/internal/processor"
)

// Restore returns the open state and the resume position. An empty file restores a
// fresh engine that starts at Kafka offset 0.
func (s *Store) Restore(ctx context.Context, latenessMinutes int64) (fire.Snapshot, processor.Position, error) {
	snapshot := fire.Snapshot{Clock: fire.NewClock(latenessMinutes)}
	position := processor.Position{FeedOffset: -1}
	if err := s.readMeta(ctx, &snapshot, &position); err != nil {
		return snapshot, position, err
	}
	var err error
	if snapshot.Groups, err = s.groups(ctx, selectOpenGroups); err != nil {
		return snapshot, position, err
	}
	members, err := s.detections(ctx, selectOpenMembers)
	if err != nil {
		return snapshot, position, err
	}
	loose, err := s.detections(ctx, selectLooseDetections, snapshot.Clock.Watermark-fire.LinkMinutes)
	snapshot.Detections = append(members, loose...)
	return snapshot, position, err
}

func (s *Store) readMeta(ctx context.Context, snapshot *fire.Snapshot, position *processor.Position) error {
	readers := []struct {
		key   string
		apply func(string) error
	}{
		{metaKafkaOffset, intInto(&position.KafkaOffset)},
		{metaFeedOffset, intInto(&position.FeedOffset)},
		{metaNextGroup, intInto(&snapshot.NextGroup)},
		{metaClock, func(v string) error { return json.Unmarshal([]byte(v), snapshot.Clock) }},
	}
	for _, reader := range readers {
		var value string
		err := s.db.QueryRowContext(ctx, selectMetaSQL, reader.key).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if err = reader.apply(value); err != nil {
			return err
		}
	}
	return nil
}

func intInto(target *int64) func(string) error {
	return func(value string) (err error) {
		*target, err = strconv.ParseInt(value, 10, 64)
		return err
	}
}

// Detection implements fire.Loader.
func (s *Store) Detection(key string) (fire.Detection, bool, error) {
	list, err := s.detections(context.Background(), selectDetection, key)
	if err != nil || len(list) == 0 {
		return fire.Detection{}, false, err
	}
	return list[0], true, nil
}

// Group implements fire.Loader.
func (s *Store) Group(id int64) (fire.GroupRecord, []fire.Detection, error) {
	ctx := context.Background()
	groups, err := s.groups(ctx, selectGroupSQL, id)
	if err != nil || len(groups) == 0 {
		return fire.GroupRecord{ID: id}, nil, err
	}
	members, err := s.detections(ctx, selectMembersSQL, id)
	return groups[0], members, err
}

// RefTaken implements fire.Loader.
func (s *Store) RefTaken(ref string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(context.Background(), refTakenSQL, ref).Scan(&n)
	return n > 0, err
}

func (s *Store) detections(ctx context.Context, query string, args ...any) ([]fire.Detection, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []fire.Detection
	for rows.Next() {
		var d fire.Detection
		var status string
		err = rows.Scan(&d.Key, &d.Satellite, &d.Minute, &d.Latitude, &d.Longitude, &d.Confidence, &d.FRPHundredths, &status, &d.Group)
		if err != nil {
			return nil, err
		}
		d.Status = fire.Status(status)
		list = append(list, d)
	}
	return list, rows.Err()
}

func (s *Store) groups(ctx context.Context, query string, args ...any) ([]fire.GroupRecord, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []fire.GroupRecord
	for rows.Next() {
		var g fire.GroupRecord
		err = rows.Scan(&g.ID, &g.Ref, &g.MinMinute, &g.MaxMinute, &g.Size, &g.Closed, &g.Revision, &g.LastHash,
			&g.LastPayload, &g.MergedInto, &g.FireStatus)
		if err != nil {
			return nil, err
		}
		list = append(list, g)
	}
	return list, rows.Err()
}

// Pending is one outbox row waiting for Kafka.
type Pending struct {
	Seq           int64
	HazardID      string
	MessageID     string
	Payload       []byte
	ReceivedAt    time.Time
	CorrelationID string
	TraceParent   string
}

// PendingOutbox returns the oldest unsent rows in send order.
func (s *Store) PendingOutbox(ctx context.Context, limit int) ([]Pending, error) {
	rows, err := s.db.QueryContext(ctx, selectPendingSQL, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Pending
	for rows.Next() {
		var p Pending
		var received string
		if err = rows.Scan(&p.Seq, &p.HazardID, &p.MessageID, &p.Payload, &received, &p.CorrelationID, &p.TraceParent); err != nil {
			return nil, err
		}
		p.ReceivedAt, _ = time.Parse(time.RFC3339Nano, received)
		list = append(list, p)
	}
	return list, rows.Err()
}

// MarkSent removes rows up to seq after Kafka acknowledged them.
func (s *Store) MarkSent(ctx context.Context, seq int64) error {
	_, err := s.db.ExecContext(ctx, deleteSentSQL, seq)
	return err
}
