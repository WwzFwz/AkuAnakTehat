package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/query"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"strings"
	"time"
)

const (
	hazardColumns = `hazard_id::text, source, source_ref_id, hazard_type, severity, area_name, latitude, longitude,
  occurred_at, ingested_at, attributes`

	sqlGetHazard = `SELECT ` + hazardColumns + ` FROM hazard_events WHERE hazard_id = $1::uuid`

	sqlSourceStatuses = `SELECT source, status, stale_since, last_attempt_at FROM source_status`
)

// ListPerUnit reads every shard at once. Each shard applies the full filter and
// returns limit+1 rows, so the merged result can tell whether another page exists.
func (s *ShardSet) ListPerUnit(ctx context.Context, filter query.HazardFilter) []query.UnitPage {
	statement, args := listStatement(filter)
	return fanOut(ctx, s.Shards, func(ctx context.Context, shard *Shard) query.UnitPage {
		page := query.UnitPage{Unit: shard.Name}
		page.Err = s.readShard(ctx, shard, func(ctx context.Context, pool *pgxpool.Pool) error {
			events, err := queryEvents(ctx, pool, statement, args)
			page.Events = events
			return err
		})
		return page
	})
}

func listStatement(filter query.HazardFilter) (string, []any) {
	var sql strings.Builder
	var args []any
	arg := func(value any) string {
		args = append(args, value)
		return fmt.Sprintf("$%d", len(args))
	}
	sql.WriteString(`SELECT ` + hazardColumns + ` FROM hazard_events WHERE true`)
	if filter.Type != "" {
		sql.WriteString(" AND hazard_type = " + arg(filter.Type))
	}
	if filter.Severity != "" {
		sql.WriteString(" AND severity = " + arg(filter.Severity))
	}
	if filter.Since != nil {
		sql.WriteString(" AND occurred_at >= " + arg(*filter.Since))
	}
	if filter.Cursor != nil {
		stamp, id := arg(filter.Cursor.OccurredAt), arg(filter.Cursor.HazardID)
		sql.WriteString(" AND (occurred_at, hazard_id) < (" + stamp + ", " + id + "::uuid)")
	}
	sql.WriteString(" ORDER BY occurred_at DESC, hazard_id DESC LIMIT " + arg(filter.Limit+1))
	return sql.String(), args
}

func queryEvents(ctx context.Context, pool *pgxpool.Pool, statement string, args []any) ([]hazard.Event, error) {
	rows, err := pool.Query(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (hazard.Event, error) { return scanEvent(row) })
}

// Get reads the owning shard only, from the primary first for the freshest copy.
func (s *ShardSet) Get(ctx context.Context, hazardID string) (hazard.Event, error) {
	shard := s.ShardFor(hazardID)
	var event hazard.Event
	err := s.readShard(ctx, shard, func(ctx context.Context, pool *pgxpool.Pool) error {
		var err error
		event, err = scanEvent(pool.QueryRow(ctx, sqlGetHazard, hazardID))
		if errors.Is(err, pgx.ErrNoRows) {
			return definitiveError{query.ErrNotFound}
		}
		return err
	})
	if errors.Is(err, query.ErrNotFound) {
		return event, query.ErrNotFound
	}
	if err != nil {
		return event, fmt.Errorf("%w: %s", query.ErrUnitUnavailable, shard.Name)
	}
	return event, nil
}

// SourceStatuses picks, for every source, the most recent status found on any shard,
// because statuses are written to all shards and a shard that was down holds old ones.
func (s *ShardSet) SourceStatuses(ctx context.Context) ([]query.SourceStatus, error) {
	perShard := fanOut(ctx, s.Shards, func(ctx context.Context, shard *Shard) []timedStatus {
		var statuses []timedStatus
		_ = s.readShard(ctx, shard, func(ctx context.Context, pool *pgxpool.Pool) error {
			var err error
			statuses, err = readStatuses(ctx, pool)
			return err
		})
		return statuses
	})
	latest := map[string]timedStatus{}
	for _, statuses := range perShard {
		for _, status := range statuses {
			if current, ok := latest[status.Source]; !ok || status.at.After(current.at) {
				latest[status.Source] = status
			}
		}
	}
	return orderedStatuses(latest), nil
}

type timedStatus struct {
	query.SourceStatus
	at time.Time
}

func readStatuses(ctx context.Context, pool *pgxpool.Pool) ([]timedStatus, error) {
	rows, err := pool.Query(ctx, sqlSourceStatuses)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (timedStatus, error) {
		var status timedStatus
		var stale, attempted pgtype.Timestamptz
		if err := row.Scan(&status.Source, &status.Status, &stale, &attempted); err != nil {
			return status, err
		}
		if stale.Valid {
			stamp := stale.Time.UTC()
			status.StaleSince = &stamp
		}
		status.at = attempted.Time
		return status, nil
	})
}

func orderedStatuses(latest map[string]timedStatus) []query.SourceStatus {
	result := make([]query.SourceStatus, 0, len(latest))
	for _, source := range hazard.Sources {
		if status, ok := latest[source]; ok {
			result = append(result, status.SourceStatus)
		}
	}
	return result
}

func scanEvent(row pgx.Row) (hazard.Event, error) {
	var event hazard.Event
	var attributes []byte
	err := row.Scan(&event.ID, &event.Source, &event.SourceRefID, &event.Type, &event.Severity, &event.Area,
		&event.Latitude, &event.Longitude, &event.OccurredAt, &event.IngestedAt, &attributes)
	if err != nil {
		return hazard.Event{}, err
	}
	event.OccurredAt, event.IngestedAt = event.OccurredAt.UTC(), event.IngestedAt.UTC()
	event.Attributes = map[string]json.RawMessage{}
	if len(attributes) > 0 {
		err = json.Unmarshal(attributes, &event.Attributes)
	}
	if event.Attributes == nil {
		event.Attributes = map[string]json.RawMessage{}
	}
	return event, err
}
