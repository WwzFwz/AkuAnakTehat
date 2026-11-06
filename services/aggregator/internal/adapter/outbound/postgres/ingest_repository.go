package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/ingest"
	"example.com/akuanaktehat/aggregator/internal/domain/tsunami"
	"github.com/jackc/pgx/v5"
)

const (
	sqlFindHazard = `SELECT hazard_id::text, source, source_ref_id, hazard_type, severity, area_name, latitude, longitude,
  occurred_at, ingested_at, attributes, version, content_hash, updated_at, last_seen_at, applied_stream, applied_offset
FROM hazard_events WHERE hazard_id = $1::uuid FOR UPDATE`

	sqlPutHazard = `INSERT INTO hazard_events (hazard_id, source, source_ref_id, hazard_type, severity, area_name, latitude,
  longitude, occurred_at, ingested_at, attributes, version, content_hash, updated_at, last_seen_at, applied_stream, applied_offset)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
ON CONFLICT (hazard_id) DO UPDATE SET severity = excluded.severity, area_name = excluded.area_name,
  latitude = excluded.latitude, longitude = excluded.longitude, occurred_at = excluded.occurred_at,
  attributes = excluded.attributes, version = excluded.version, content_hash = excluded.content_hash,
  updated_at = excluded.updated_at, last_seen_at = excluded.last_seen_at,
  applied_stream = excluded.applied_stream, applied_offset = excluded.applied_offset`

	sqlFindWarning = `SELECT payload, applied_stream, applied_offset FROM tsunami_warnings WHERE warning_id = $1 FOR UPDATE`

	sqlPutWarning = `INSERT INTO tsunami_warnings (warning_id, related_event_id, payload, updated_at, applied_stream, applied_offset)
VALUES ($1, $2, $3, now(), $4, $5)
ON CONFLICT (warning_id) DO UPDATE SET payload = excluded.payload, updated_at = excluded.updated_at,
  applied_stream = excluded.applied_stream, applied_offset = excluded.applied_offset`

	sqlWarningsFor = `SELECT payload FROM tsunami_warnings WHERE related_event_id = $1 ORDER BY warning_id`

	sqlAppendOutbox = `INSERT INTO outbox (event_id, hazard_id, version, payload, created_at) VALUES ($1, $2, $3, $4, $5)`
)

func (t *transaction) FindHazard(ctx context.Context, hazardID string) (ingest.StoredHazard, bool, error) {
	ctx, cancel := t.bounded(ctx)
	defer cancel()
	var stored ingest.StoredHazard
	var attributes []byte
	r, e := &stored.Record, &stored.Record.Event
	err := t.tx.QueryRow(ctx, sqlFindHazard, hazardID).Scan(&e.ID, &e.Source, &e.SourceRefID, &e.Type, &e.Severity,
		&e.Area, &e.Latitude, &e.Longitude, &e.OccurredAt, &e.IngestedAt, &attributes, &r.Version, &r.Hash,
		&r.UpdatedAt, &r.LastSeenAt, &stored.Applied.Stream, &stored.Applied.Offset)
	if errors.Is(err, pgx.ErrNoRows) {
		return stored, false, nil
	}
	if err != nil {
		return stored, false, err
	}
	e.OccurredAt, e.IngestedAt = e.OccurredAt.UTC(), e.IngestedAt.UTC()
	return stored, true, json.Unmarshal(attributes, &e.Attributes)
}

func (t *transaction) PutHazard(ctx context.Context, stored ingest.StoredHazard) error {
	ctx, cancel := t.bounded(ctx)
	defer cancel()
	r, e := stored.Record, stored.Record.Event
	attributes, err := json.Marshal(e.Attributes)
	if err != nil {
		return err
	}
	_, err = t.tx.Exec(ctx, sqlPutHazard, e.ID, e.Source, e.SourceRefID, e.Type, e.Severity, e.Area, e.Latitude,
		e.Longitude, e.OccurredAt, e.IngestedAt, attributes, r.Version, r.Hash, r.UpdatedAt, r.LastSeenAt,
		stored.Applied.Stream, stored.Applied.Offset)
	return err
}

func (t *transaction) FindWarning(ctx context.Context, warningID string) (ingest.StoredWarning, bool, error) {
	ctx, cancel := t.bounded(ctx)
	defer cancel()
	var stored ingest.StoredWarning
	var payload []byte
	err := t.tx.QueryRow(ctx, sqlFindWarning, warningID).Scan(&payload, &stored.Applied.Stream, &stored.Applied.Offset)
	if errors.Is(err, pgx.ErrNoRows) {
		return stored, false, nil
	}
	if err != nil {
		return stored, false, err
	}
	return stored, true, json.Unmarshal(payload, &stored.Warning)
}

func (t *transaction) PutWarning(ctx context.Context, stored ingest.StoredWarning) error {
	ctx, cancel := t.bounded(ctx)
	defer cancel()
	payload, err := json.Marshal(stored.Warning)
	if err != nil {
		return err
	}
	w := stored.Warning
	_, err = t.tx.Exec(ctx, sqlPutWarning, w.ID, w.RelatedID, payload, stored.Applied.Stream, stored.Applied.Offset)
	return err
}

func (t *transaction) WarningsFor(ctx context.Context, relatedEventID string) ([]tsunami.Warning, error) {
	ctx, cancel := t.bounded(ctx)
	defer cancel()
	rows, err := t.tx.Query(ctx, sqlWarningsFor, relatedEventID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (tsunami.Warning, error) {
		var payload []byte
		var warning tsunami.Warning
		if err := row.Scan(&payload); err != nil {
			return warning, err
		}
		return warning, json.Unmarshal(payload, &warning)
	})
}

func (t *transaction) AppendOutbox(ctx context.Context, event ingest.OutboxEvent) error {
	ctx, cancel := t.bounded(ctx)
	defer cancel()
	_, err := t.tx.Exec(ctx, sqlAppendOutbox, event.EventID, event.HazardID, event.Version, event.Payload, event.CreatedAt)
	return err
}
