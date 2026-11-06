package ingest

import (
	"context"
	"encoding/json"
	"example.com/akuanaktehat/aggregator/internal/application/canonicalize"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"example.com/akuanaktehat/aggregator/internal/domain/tsunami"
	"fmt"
)

const codeRecordsUnprocessed = "records_unprocessed"

func (s *Service) handlePollResponse(ctx context.Context, message Message) (Result, error) {
	if message.Truncation.Truncated {
		return s.finishPoll(ctx, message, s.parkResult(ctx, message, canonicalize.ErrOversized))
	}
	items, err := canonicalize.Decode(message.Endpoint, message.Payload, s.Adaptations)
	if err != nil {
		return s.finishPoll(ctx, message, s.parkResult(ctx, message, err))
	}
	var total Result
	for _, item := range items {
		result, err := s.applyPollItem(ctx, message, item)
		if err != nil {
			return total, err
		}
		result.UnknownFields = item.Unknown
		total.add(result)
	}
	return s.finishPoll(ctx, message, partialResult{result: total})
}

// partialResult carries a result together with an error from an earlier step.
type partialResult struct {
	result Result
	err    error
}

func (s *Service) parkResult(ctx context.Context, message Message, failure error) partialResult {
	result, err := s.park(ctx, message, failure, recordRef{})
	return partialResult{result: result, err: err}
}

// finishPoll advances the poll position only after every record is stored or parked,
// so a position never runs ahead of data.
func (s *Service) finishPoll(ctx context.Context, message Message, done partialResult) (Result, error) {
	if done.err != nil {
		return done.result, done.err
	}
	if !message.PollPosition.IsZero() {
		if err := s.Store.SavePollPosition(ctx, message.Endpoint, message.PollPosition); err != nil {
			return done.result, err
		}
	}
	status := PollStatus{Endpoint: message.Endpoint, Outcome: PollHealthy, AttemptedAt: message.ReceivedAt}
	if done.result.Unprocessed > 0 {
		status.Outcome, status.Code = PollDegraded, codeRecordsUnprocessed
	}
	return done.result, s.Store.RecordPoll(ctx, status)
}

func (s *Service) applyPollItem(ctx context.Context, message Message, item canonicalize.Item) (Result, error) {
	ref := refOf(message, item)
	switch {
	case item.Err != nil:
		return s.park(ctx, message, item.Err, ref)
	case item.Warning != nil:
		return s.applyWarningInOwnTx(ctx, message, ref, *item.Warning)
	case item.Seismic != nil:
		return s.applyInOwnTx(ctx, s.seismicChange(message, item), ref)
	case item.Volcanic != nil:
		return s.applyInOwnTx(ctx, s.volcanicChange(message, item), ref)
	}
	return s.park(ctx, message, fmt.Errorf("%w: record tanpa isi", canonicalize.ErrMalformed), ref)
}

func (s *Service) seismicChange(message Message, item canonicalize.Item) plannedChange {
	input := *item.Seismic
	build := func(ctx context.Context, tx Tx) (hazard.Event, error) {
		warnings, err := tx.WarningsFor(ctx, input.ID)
		if err != nil {
			return hazard.Event{}, err
		}
		return canonicalize.MapSeismic(input, warnings), nil
	}
	return plannedChange{message: message, hazardID: item.HazardID, publish: message.Kind != KindCatalogRecord, build: build}
}

func (s *Service) volcanicChange(message Message, item canonicalize.Item) plannedChange {
	input := *item.Volcanic
	build := func(context.Context, Tx) (hazard.Event, error) {
		event, err := canonicalize.MapVolcanic(input, s.Volcanoes)
		if err != nil {
			return hazard.Event{}, permanent(err)
		}
		return event, nil
	}
	return plannedChange{message: message, hazardID: item.HazardID, publish: true, build: build}
}

// applyWarningInOwnTx stores a warning next to its earthquake and re-correlates that
// earthquake. The warning lives on the earthquake's unit even before the earthquake arrives.
func (s *Service) applyWarningInOwnTx(ctx context.Context, message Message, ref recordRef, warning tsunami.Warning) (Result, error) {
	var result Result
	err := s.Store.WithHazardTx(ctx, ref.hazardID, func(tx Tx) error {
		var err error
		result, err = s.applyWarning(ctx, tx, message, ref, warning)
		return err
	})
	if failure, ok := asPermanent(err); ok {
		return s.park(ctx, message, failure, ref)
	}
	return result, err
}

func (s *Service) applyWarning(ctx context.Context, tx Tx, message Message, ref recordRef, warning tsunami.Warning) (Result, error) {
	change := plannedChange{message: message, hazardID: ref.hazardID, publish: true}
	stored, found, err := tx.FindWarning(ctx, warning.ID)
	switch {
	case err != nil:
		return Result{}, err
	case found && message.Position.Before(stored.Applied):
		return Result{Stale: 1}, nil
	case found && stored.Warning.RelatedID != warning.RelatedID:
		return Result{}, permanent(fmt.Errorf("%w: related_event_id warning tidak boleh berubah", canonicalize.ErrInvalidValue))
	}
	change.build = func(ctx context.Context, tx Tx) (hazard.Event, error) {
		return correlated(ctx, tx, warning)
	}
	target := holdTarget{change: change, ref: ref}
	return underHold(ctx, tx, target, func() (Result, error) {
		if err := tx.PutWarning(ctx, StoredWarning{Warning: warning, Applied: message.Position}); err != nil {
			return Result{}, err
		}
		return recorrelate(ctx, tx, change)
	})
}

func recorrelate(ctx context.Context, tx Tx, change plannedChange) (Result, error) {
	stored, found, err := tx.FindHazard(ctx, change.hazardID)
	if err != nil || !found {
		return Result{Stored: 1}, err
	}
	event, err := change.build(ctx, tx)
	if err != nil {
		return Result{}, err
	}
	event.ID = change.hazardID
	return write(ctx, tx, pendingWrite{change: change, event: event, existing: existingRow{stored, true}})
}

func correlated(ctx context.Context, tx Tx, warning tsunami.Warning) (hazard.Event, error) {
	stored, _, err := tx.FindHazard(ctx, hazard.NewHazardID(hazard.SourceBMKG, warning.RelatedID))
	if err != nil {
		return hazard.Event{}, err
	}
	warnings, err := tx.WarningsFor(ctx, warning.RelatedID)
	if err != nil {
		return hazard.Event{}, err
	}
	event := stored.Record.Event
	event.Attributes = cloneAttributes(event.Attributes)
	canonicalize.Correlate(&event, warnings)
	return event, nil
}

func cloneAttributes(attributes map[string]json.RawMessage) map[string]json.RawMessage {
	clone := make(map[string]json.RawMessage, len(attributes))
	for key, value := range attributes {
		clone[key] = value
	}
	return clone
}
