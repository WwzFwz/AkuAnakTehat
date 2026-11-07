package postgres

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/application/analytics"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

// periodFilter selects occurred_at in [$1, $2) with open bounds when NULL.
const periodFilter = `($1::timestamptz IS NULL OR occurred_at >= $1) AND ($2::timestamptz IS NULL OR occurred_at < $2)`

// hasTsunami matches SEISMIC rows that carry at least one tsunami warning.
const hasTsunami = `hazard_type = 'SEISMIC' AND jsonb_typeof(attributes->'tsunami_warnings') = 'array'
  AND jsonb_array_length(attributes->'tsunami_warnings') > 0`

const (
	sqlTotals = `SELECT hazard_type, count(*) FROM hazard_events WHERE ` + periodFilter + ` GROUP BY hazard_type
UNION ALL SELECT 'TSUNAMI', count(*) FROM hazard_events WHERE ` + periodFilter + ` AND ` + hasTsunami

	sqlSeries = `SELECT hazard_type, date_trunc($3, occurred_at, 'UTC'), count(*) FROM hazard_events
WHERE ` + periodFilter + ` GROUP BY 1, 2
UNION ALL SELECT 'TSUNAMI', date_trunc($3, occurred_at, 'UTC'), count(*) FROM hazard_events
WHERE ` + periodFilter + ` AND ` + hasTsunami + ` GROUP BY 2`

	sqlBySeverity = `SELECT hazard_type, severity, count(*) FROM hazard_events WHERE ` + periodFilter + ` GROUP BY 1, 2`

	sqlByArea = `SELECT area_name, hazard_type, count(*) FROM hazard_events WHERE ` + periodFilter + ` GROUP BY 1, 2`
)

// CountPerUnit runs the four aggregates on every shard, each inside one read.
func (s *ShardSet) CountPerUnit(ctx context.Context, period analytics.Period) []analytics.UnitCounts {
	return fanOut(ctx, s.Shards, func(ctx context.Context, shard *Shard) analytics.UnitCounts {
		unit := analytics.UnitCounts{Unit: shard.Name}
		unit.Err = s.readShard(ctx, shard, func(ctx context.Context, pool *pgxpool.Pool) error {
			var err error
			unit, err = countUnit(ctx, pool, period)
			unit.Unit = shard.Name
			return err
		})
		return unit
	})
}

func countUnit(ctx context.Context, pool *pgxpool.Pool, period analytics.Period) (analytics.UnitCounts, error) {
	var unit analytics.UnitCounts
	from, to := optionalTime(period.From), optionalTime(period.To)
	queries := []struct {
		target *[]analytics.Count
		query  countQuery
		args   []any
	}{
		{&unit.Totals, countQuery{sqlTotals, scanTypeCount}, []any{from, to}},
		{&unit.Series, countQuery{sqlSeries, scanSeriesCount}, []any{from, to, period.Bucket}},
		{&unit.Severity, countQuery{sqlBySeverity, scanSeverityCount}, []any{from, to}},
		{&unit.Areas, countQuery{sqlByArea, scanAreaCount}, []any{from, to}},
	}
	for _, q := range queries {
		counts, err := q.query.run(ctx, pool, q.args)
		if err != nil {
			return unit, err
		}
		*q.target = counts
	}
	return unit, nil
}

// countQuery is one aggregate statement and the scanner of its rows.
type countQuery struct {
	statement string
	scan      func(pgx.CollectableRow) (analytics.Count, error)
}

func (q countQuery) run(ctx context.Context, pool *pgxpool.Pool, args []any) ([]analytics.Count, error) {
	rows, err := pool.Query(ctx, q.statement, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, q.scan)
}

func scanTypeCount(row pgx.CollectableRow) (analytics.Count, error) {
	var count analytics.Count
	return count, row.Scan(&count.HazardType, &count.N)
}

func scanSeriesCount(row pgx.CollectableRow) (analytics.Count, error) {
	var count analytics.Count
	err := row.Scan(&count.HazardType, &count.Start, &count.N)
	count.Start = count.Start.UTC()
	return count, err
}

func scanSeverityCount(row pgx.CollectableRow) (analytics.Count, error) {
	var count analytics.Count
	return count, row.Scan(&count.HazardType, &count.Severity, &count.N)
}

func scanAreaCount(row pgx.CollectableRow) (analytics.Count, error) {
	var count analytics.Count
	return count, row.Scan(&count.Area, &count.HazardType, &count.N)
}

func optionalTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return *value
}
