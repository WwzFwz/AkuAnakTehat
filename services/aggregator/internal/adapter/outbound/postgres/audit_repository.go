package postgres

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/application/audit"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"strings"
)

const (
	sqlRefIDs       = `SELECT source_ref_id FROM hazard_events WHERE source = $1`
	sqlHazardExists = `SELECT EXISTS (SELECT 1 FROM hazard_events WHERE hazard_id = $1::uuid)`
)

// EventsPerUnit reads every shard in ingestion order with the same filter and cursor.
func (s *ShardSet) EventsPerUnit(ctx context.Context, filter audit.EventFilter) []audit.UnitEvents {
	statement, args := auditStatement(filter)
	return fanOut(ctx, s.Shards, func(ctx context.Context, shard *Shard) audit.UnitEvents {
		unit := audit.UnitEvents{Unit: shard.Name}
		unit.Err = s.readShard(ctx, shard, func(ctx context.Context, pool *pgxpool.Pool) error {
			var err error
			unit.Events, err = queryEvents(ctx, pool, statement, args)
			return err
		})
		return unit
	})
}

func auditStatement(filter audit.EventFilter) (string, []any) {
	var sql strings.Builder
	var args []any
	arg := func(value any) string {
		args = append(args, value)
		return fmt.Sprintf("$%d", len(args))
	}
	sql.WriteString(`SELECT ` + hazardColumns + ` FROM hazard_events WHERE true`)
	if filter.Source != "" {
		sql.WriteString(" AND source = " + arg(filter.Source))
	}
	if filter.Since != nil {
		sql.WriteString(" AND ingested_at >= " + arg(*filter.Since))
	}
	if filter.After != nil {
		stamp, id := arg(filter.After.IngestedAt), arg(filter.After.HazardID)
		sql.WriteString(" AND (ingested_at, hazard_id) > (" + stamp + ", " + id + "::uuid)")
	}
	sql.WriteString(" ORDER BY ingested_at, hazard_id LIMIT " + arg(filter.Limit+1))
	return sql.String(), args
}

// RefIDsPerUnit returns every source_ref_id of source on each shard. Sorting happens
// in Go, by bytes, as Appendix A requires.
func (s *ShardSet) RefIDsPerUnit(ctx context.Context, source string) []audit.UnitRefIDs {
	return fanOut(ctx, s.Shards, func(ctx context.Context, shard *Shard) audit.UnitRefIDs {
		unit := audit.UnitRefIDs{Unit: shard.Name}
		unit.Err = s.readShard(ctx, shard, func(ctx context.Context, pool *pgxpool.Pool) error {
			rows, err := pool.Query(ctx, sqlRefIDs, source)
			if err != nil {
				return err
			}
			unit.RefIDs, err = pgx.CollectRows(rows, pgx.RowTo[string])
			return err
		})
		return unit
	})
}

// OwnerOf names the shard that owns hazardID and says whether it holds the row.
func (s *ShardSet) OwnerOf(ctx context.Context, hazardID string) (string, audit.Presence) {
	shard := s.ShardFor(hazardID)
	if !validUUID(hazardID) {
		return shard.Name, audit.Absent
	}
	var exists bool
	err := s.readShard(ctx, shard, func(ctx context.Context, pool *pgxpool.Pool) error {
		return pool.QueryRow(ctx, sqlHazardExists, hazardID).Scan(&exists)
	})
	switch {
	case err != nil:
		return shard.Name, audit.Unknown
	case exists:
		return shard.Name, audit.Present
	}
	return shard.Name, audit.Absent
}

func validUUID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, r := range id {
		isDash := i == 8 || i == 13 || i == 18 || i == 23
		isHex := (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')
		if isDash != (r == '-') || (!isDash && !isHex) {
			return false
		}
	}
	return true
}
