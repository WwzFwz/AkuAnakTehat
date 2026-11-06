package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/canonicalize"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"fmt"
	"time"
)

// permanentError marks a failure found inside a transaction that no retry can fix.
// The transaction rolls back, and the record is parked instead.
type permanentError struct{ err error }

func (p permanentError) Error() string { return p.err.Error() }
func (p permanentError) Unwrap() error { return p.err }

func permanent(err error) error { return permanentError{err: err} }

func asPermanent(err error) (error, bool) {
	var p permanentError
	if errors.As(err, &p) {
		return p.err, true
	}
	if tooLarge := eventTooLarge(err); tooLarge != nil {
		return tooLarge, true
	}
	return nil, false
}

// plannedChange is a HazardEvent that is built inside the owning unit's transaction,
// because seismic events need the warnings stored next to them.
type plannedChange struct {
	message  Message
	hazardID string
	publish  bool
	build    func(context.Context, Tx) (hazard.Event, error)
}

func fixedEvent(event hazard.Event) func(context.Context, Tx) (hazard.Event, error) {
	return func(context.Context, Tx) (hazard.Event, error) { return event, nil }
}

func (s *Service) applyInOwnTx(ctx context.Context, change plannedChange, ref recordRef) (Result, error) {
	var result Result
	err := s.Store.WithHazardTx(ctx, change.hazardID, func(tx Tx) error {
		var err error
		result, err = s.applyUnlessHeld(ctx, tx, change, ref)
		return err
	})
	if failure, ok := asPermanent(err); ok {
		return s.park(ctx, change.message, failure, ref)
	}
	return result, err
}

func (r recordRef) unprocessedID(message Message) string {
	if r.payload != nil {
		return r.messageID
	}
	return message.ID
}

// applyUnlessHeld keeps per-hazard order: while an earlier record of the same hazard
// waits in unprocessed, this one waits behind it.
func (s *Service) applyUnlessHeld(ctx context.Context, tx Tx, change plannedChange, ref recordRef) (Result, error) {
	target := holdTarget{change: change, ref: ref}
	return underHold(ctx, tx, target, func() (Result, error) { return s.applyChange(ctx, tx, change) })
}

// holdTarget is the record that wants to change a hazard.
type holdTarget struct {
	change plannedChange
	ref    recordRef
}

// underHold runs apply only when no other record holds the hazard. The holder itself
// may run; once it succeeds it is marked recovered and the hold passes to the next
// waiting record in received order.
func underHold(ctx context.Context, tx Tx, target holdTarget, apply func() (Result, error)) (Result, error) {
	hazardID := target.change.hazardID
	blocker, held, err := tx.HeldBy(ctx, hazardID)
	if err != nil {
		return Result{}, err
	}
	self := target.ref.unprocessedID(target.change.message)
	if held && blocker != self {
		reason := fmt.Errorf("%w: %s", ErrHeldBehind, blocker)
		row := newUnprocessed(target.change.message, reason, target.ref)
		row.HazardID = hazardID
		saved, err := saveOnce(ctx, tx, row)
		return Result{Held: 1, Unresolved: []string{saved}}, err
	}
	result, err := apply()
	if err == nil && held {
		err = tx.Release(ctx, hazardID, self)
	}
	return result, err
}

// existingRow is what the unit holds for a hazard before a change is applied.
type existingRow struct {
	stored StoredHazard
	found  bool
}

// pendingWrite is a built event waiting to be written over existingRow.
type pendingWrite struct {
	change   plannedChange
	event    hazard.Event
	existing existingRow
}

func (s *Service) applyChange(ctx context.Context, tx Tx, change plannedChange) (Result, error) {
	stored, found, err := tx.FindHazard(ctx, change.hazardID)
	if err != nil {
		return Result{}, err
	}
	if found && change.message.Position.Before(stored.Applied) {
		return Result{Stale: 1}, nil
	}
	event, err := change.build(ctx, tx)
	if err != nil {
		return Result{}, err
	}
	event.ID = change.hazardID
	return write(ctx, tx, pendingWrite{change: change, event: event, existing: existingRow{stored, found}})
}

// write stores the pending event. Unchanged content keeps the version; changed
// content gets a new version and, when published, one outbox event.
func write(ctx context.Context, tx Tx, pending pendingWrite) (Result, error) {
	now, err := tx.Now(ctx)
	if err != nil {
		return Result{}, err
	}
	next, changed, err := nextRecord(pending.event, pending.existing, now)
	if err != nil {
		return Result{}, permanent(fmt.Errorf("%w: isi event tidak dapat di-hash", canonicalize.ErrInvalidValue))
	}
	next.Applied = laterPosition(pending.change.message.Position, pending.existing.stored.Applied)
	if !changed {
		return Result{Unchanged: 1}, tx.PutHazard(ctx, next)
	}
	if !pending.change.publish {
		return Result{Stored: 1}, tx.PutHazard(ctx, next)
	}
	event, err := outboxEvent(next.Record, pending.change.message.CorrelationID)
	if err != nil {
		return Result{}, err
	}
	if err = tx.PutHazard(ctx, next); err != nil {
		return Result{}, err
	}
	return Result{Stored: 1}, tx.AppendOutbox(ctx, event)
}

func nextRecord(event hazard.Event, existing existingRow, now time.Time) (StoredHazard, bool, error) {
	hash, err := hazard.ContentHash(event)
	if err != nil {
		return StoredHazard{}, false, err
	}
	next := hazard.Record{Event: event, Version: 1, Hash: hash, UpdatedAt: now, LastSeenAt: now}
	next.Event.IngestedAt = now
	if !existing.found {
		return StoredHazard{Record: next}, true, nil
	}
	old := existing.stored.Record
	next.Event.IngestedAt = old.Event.IngestedAt
	next.Version = old.Version
	if bytes.Equal(hash, old.Hash) {
		next.UpdatedAt = old.UpdatedAt
		return StoredHazard{Record: next}, false, nil
	}
	next.Version++
	return StoredHazard{Record: next}, true, nil
}

func laterPosition(incoming, stored Position) Position {
	if incoming.Before(stored) {
		return stored
	}
	return incoming
}

// outboxEvent builds the envelope first, so an oversized event is refused before
// anything is written. The outbox row itself is appended after the hazard row it
// references.
func outboxEvent(record hazard.Record, correlationID string) (OutboxEvent, error) {
	eventID, err := hazard.UUID()
	if err != nil {
		return OutboxEvent{}, err
	}
	now := record.UpdatedAt
	envelope := Envelope{1, eventID, "hazard.upserted", record.Event.ID, record.Version, correlationID, now, record.Event}
	payload, err := json.Marshal(envelope)
	if err != nil {
		return OutboxEvent{}, permanent(fmt.Errorf("%w: envelope tidak dapat dibentuk", canonicalize.ErrInvalidValue))
	}
	if len(payload) > hazard.MaxEventBytes {
		return OutboxEvent{}, hazard.ErrEventTooLarge
	}
	return OutboxEvent{EventID: eventID, HazardID: record.Event.ID, Version: record.Version, Payload: payload, CreatedAt: now}, nil
}
