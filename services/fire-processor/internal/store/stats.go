package store

import "context"

// Stats are the counts reported on /stats and as gauges.
type Stats struct {
	SingleDetections int64            `json:"single_detections"`
	LateDetections   int64            `json:"late_detections"`
	OutboxPending    int64            `json:"outbox_pending"`
	Fires            map[string]int64 `json:"fires_by_status"`
}

// ReadStats counts from the stored state; it runs outside the processing path.
func (s *Store) ReadStats(ctx context.Context) (Stats, error) {
	stats := Stats{Fires: map[string]int64{}}
	for query, target := range map[string]*int64{countSinglesSQL: &stats.SingleDetections, countLateSQL: &stats.LateDetections,
		countOutboxSQL: &stats.OutboxPending} {
		if err := s.db.QueryRowContext(ctx, query).Scan(target); err != nil {
			return stats, err
		}
	}
	rows, err := s.db.QueryContext(ctx, countFiresSQL)
	if err != nil {
		return stats, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int64
		if err = rows.Scan(&status, &n); err != nil {
			return stats, err
		}
		stats.Fires[status] = n
	}
	return stats, rows.Err()
}

// FirePayloads returns the last HazardEvent of every fire, as the Aggregator ends up
// storing them; fire-replay writes them for the P4.6 comparison.
func (s *Store) FirePayloads(ctx context.Context) ([][]byte, error) {
	rows, err := s.db.QueryContext(ctx, selectFirePayloadsSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var payloads [][]byte
	for rows.Next() {
		var payload []byte
		if err = rows.Scan(&payload); err != nil {
			return nil, err
		}
		payloads = append(payloads, payload)
	}
	return payloads, rows.Err()
}
