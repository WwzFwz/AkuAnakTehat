package postgres

import (
	"context"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/ingest"
	"github.com/jackc/pgx/v5"
)

const (
	sqlHeldBy = `SELECT message_id FROM held_keys WHERE hazard_id = $1::uuid FOR UPDATE`
	sqlHold   = `INSERT INTO held_keys (hazard_id, message_id) VALUES ($1::uuid, $2) ON CONFLICT (hazard_id) DO NOTHING`

	sqlMarkRecovered = `UPDATE unprocessed SET status = 'recovered', resolved_at = now(), claimed_until = NULL,
  next_attempt_at = NULL WHERE message_id = $1`

	sqlNextHeld = `SELECT message_id FROM unprocessed
WHERE hazard_id = $1::uuid AND status = 'retrying' AND reason LIKE 'held_behind:%' AND message_id <> $2
ORDER BY received_at, message_id LIMIT 1 FOR UPDATE`

	sqlPassHold   = `UPDATE held_keys SET message_id = $2, held_since = now() WHERE hazard_id = $1::uuid`
	sqlMakeDue    = `UPDATE unprocessed SET next_attempt_at = now() WHERE message_id = $1`
	sqlDropHold   = `DELETE FROM held_keys WHERE hazard_id = $1::uuid`
	sqlOpenRowFor = `SELECT message_id FROM unprocessed WHERE hazard_id = $1::uuid AND payload_sha256 = $2
  AND status <> 'recovered' ORDER BY received_at LIMIT 1`
	sqlUnprocAdd = `INSERT INTO unprocessed (message_id, kind, source, endpoint, correlation_id, hazard_id, source_ref_id,
  received_at, reason, status, retryable, payload, payload_size, payload_sha256, payload_truncated, applied_stream,
  applied_offset, next_attempt_at)
VALUES ($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,NULLIF($7,''),$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
ON CONFLICT (message_id) DO UPDATE SET reason = excluded.reason, status = excluded.status,
  retryable = excluded.retryable, attempts = unprocessed.attempts + 1, last_attempt_at = now(),
  next_attempt_at = excluded.next_attempt_at, claimed_until = NULL, resolved_at = NULL,
  hazard_id = COALESCE(unprocessed.hazard_id, excluded.hazard_id)`
)

func (t *transaction) HeldBy(ctx context.Context, hazardID string) (string, bool, error) {
	ctx, cancel := t.bounded(ctx)
	defer cancel()
	var messageID string
	err := t.tx.QueryRow(ctx, sqlHeldBy, hazardID).Scan(&messageID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return messageID, err == nil, err
}

func (t *transaction) Hold(ctx context.Context, hazardID, messageID string) error {
	ctx, cancel := t.bounded(ctx)
	defer cancel()
	_, err := t.tx.Exec(ctx, sqlHold, hazardID, messageID)
	return err
}

// Release marks the resolved holder recovered and passes the hold to the oldest waiting record.
func (t *transaction) Release(ctx context.Context, hazardID, resolvedID string) error {
	ctx, cancel := t.bounded(ctx)
	defer cancel()
	if _, err := t.tx.Exec(ctx, sqlMarkRecovered, resolvedID); err != nil {
		return err
	}
	var next string
	err := t.tx.QueryRow(ctx, sqlNextHeld, hazardID, resolvedID).Scan(&next)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = t.tx.Exec(ctx, sqlDropHold, hazardID)
		return err
	}
	if err != nil {
		return err
	}
	if _, err = t.tx.Exec(ctx, sqlPassHold, hazardID, next); err != nil {
		return err
	}
	_, err = t.tx.Exec(ctx, sqlMakeDue, next)
	return err
}

func (t *transaction) OpenRowFor(ctx context.Context, hazardID, payloadSHA256 string) (string, bool, error) {
	ctx, cancel := t.bounded(ctx)
	defer cancel()
	var messageID string
	err := t.tx.QueryRow(ctx, sqlOpenRowFor, hazardID, payloadSHA256).Scan(&messageID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return messageID, err == nil, err
}

func (t *transaction) SaveUnprocessed(ctx context.Context, row ingest.Unprocessed) error {
	ctx, cancel := t.bounded(ctx)
	defer cancel()
	return insertUnprocessed(ctx, t.tx, row)
}

func insertUnprocessed(ctx context.Context, tx pgx.Tx, row ingest.Unprocessed) error {
	_, err := tx.Exec(ctx, sqlUnprocAdd, row.MessageID, row.Kind, row.Source, row.Endpoint, row.CorrelationID,
		row.HazardID, row.RefID, row.ReceivedAt, row.Reason, row.Status, row.Retryable, row.Payload,
		row.Truncation.Size, row.Truncation.SHA256, row.Truncation.Truncated, row.Position.Stream,
		row.Position.Offset, row.NextAttemptAt)
	return err
}
