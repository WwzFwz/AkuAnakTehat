package dedup

import (
	"context"
	"database/sql"

	"example.com/akuanaktehat/notifier/internal/contract"
)

const offsetsSchema = `CREATE TABLE IF NOT EXISTS consumer_offsets(topic TEXT NOT NULL,partition INTEGER NOT NULL,next_offset INTEGER NOT NULL,PRIMARY KEY(topic,partition))`

const saveOffsetSQL = `INSERT INTO consumer_offsets(topic,partition,next_offset) VALUES(?,?,?) ON CONFLICT(topic,partition) DO UPDATE SET next_offset=excluded.next_offset`

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func saveOffset(ctx context.Context, db execer, at contract.Position) error {
	_, err := db.ExecContext(ctx, saveOffsetSQL, at.Topic, at.Partition, at.Offset+1)
	return err
}

// SaveOffset stores the next offset for a record that needs no marker, such as a
// repeat, a record sent to the DLQ, or a critical event whose alert row exists.
func (s *Store) SaveOffset(ctx context.Context, at contract.Position) error {
	return saveOffset(ctx, s.DB, at)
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
