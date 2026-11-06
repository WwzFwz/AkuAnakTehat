package postgres

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/observability"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

const sqlRowsPerSource = `SELECT source, count(*) FROM hazard_events GROUP BY source`

// Monitor refreshes the storage gauges of docs/api/metrics.md. Row counts are only
// reported for shards whose relay this instance owns, so summing over instances
// never counts a shard twice.
type Monitor struct {
	Shards    *ShardSet
	Metrics   *observability.Metrics
	OwnsRelay func(shard string) bool
	Interval  time.Duration
}

func (m *Monitor) Run(ctx context.Context) {
	ticker := time.NewTicker(m.Interval)
	defer ticker.Stop()
	for {
		m.refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Monitor) refresh(ctx context.Context) {
	for _, shard := range m.Shards.Shards {
		healthy := m.probe(ctx, shard.Name, "primary", shard.Primary)
		if shard.Replica != nil {
			healthy += m.probe(ctx, shard.Name+"-r1", "replica", shard.Replica)
		}
		m.Metrics.ShardCopies.WithLabelValues(shard.Name).Set(float64(healthy))
		if m.OwnsRelay(shard.Name) {
			m.countRows(ctx, shard)
			m.countOutbox(ctx, shard)
		}
	}
	if m.OwnsRelay(m.Shards.Shards[0].Name) {
		m.countUnprocessed(ctx)
	}
}

func (m *Monitor) probe(ctx context.Context, unit, role string, pool *pgxpool.Pool) int {
	ctx, cancel := context.WithTimeout(ctx, m.Shards.ReadPolicy.UnitTimeout)
	defer cancel()
	up := pool.Ping(ctx) == nil
	m.Metrics.ShardUp.WithLabelValues(unit, role).Set(observability.Bool(up))
	if up {
		return 1
	}
	return 0
}

func (m *Monitor) countRows(ctx context.Context, shard *Shard) {
	ctx, cancel := context.WithTimeout(ctx, m.Shards.Timeout)
	defer cancel()
	rows, err := shard.Primary.Query(ctx, sqlRowsPerSource)
	if err != nil {
		return
	}
	type sourceCount struct {
		Source string
		N      float64
	}
	counts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[sourceCount])
	if err != nil {
		return
	}
	for _, count := range counts {
		m.Metrics.ShardRows.WithLabelValues(shard.Name, count.Source).Set(count.N)
	}
}

func (m *Monitor) countOutbox(ctx context.Context, shard *Shard) {
	pending, err := (&ShardOutbox{Shard: shard, Timeout: m.Shards.Timeout}).PendingCount(ctx)
	if err == nil {
		m.Metrics.OutboxPending.WithLabelValues(shard.Name).Set(float64(pending))
	}
}

func (m *Monitor) countUnprocessed(ctx context.Context) {
	totals, err := (&UnprocessedStore{ShardSet: m.Shards}).OpenByStatus(ctx)
	if err != nil {
		return
	}
	m.Metrics.UnprocessedOpen.Reset()
	for key, n := range totals {
		m.Metrics.UnprocessedOpen.WithLabelValues(key[0], key[1]).Set(float64(n))
	}
}
