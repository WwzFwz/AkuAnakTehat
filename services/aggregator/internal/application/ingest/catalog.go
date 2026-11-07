package ingest

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/application/canonicalize"
)

// HandleCatalog stores historical catalog records with one transaction per unit,
// because writing a large catalog record by record is too slow. Catalog rows never
// enter the outbox, so they raise no alerts and do not fill consumer views.
func (s *Service) HandleCatalog(ctx context.Context, messages []Message) (Result, error) {
	var total Result
	var changes []plannedChange
	var refs []recordRef
	for _, message := range messages {
		item := canonicalize.DecodeRecord(canonicalize.SeismicEndpoint, message.Payload, s.Adaptations)
		ref := recordRef{hazardID: item.HazardID, refID: item.RefID}
		if item.Err != nil {
			result, err := s.park(ctx, message, item.Err, ref)
			if err != nil {
				return total, err
			}
			total.add(result)
			continue
		}
		changes = append(changes, s.seismicChange(message, item))
		refs = append(refs, ref)
	}
	result, err := s.applyGrouped(ctx, changes, refs)
	total.add(result)
	return total, err
}

func (s *Service) applyGrouped(ctx context.Context, changes []plannedChange, refs []recordRef) (Result, error) {
	ids := make([]string, len(changes))
	for i, change := range changes {
		ids[i] = change.hazardID
	}
	var total Result
	for _, group := range s.Store.GroupByUnit(ids) {
		result, err := s.applyGroup(ctx, changes, refs, group)
		if _, failed := asPermanent(err); failed {
			result, err = s.applyEach(ctx, changes, refs, group)
		}
		if err != nil {
			return total, err
		}
		total.add(result)
	}
	return total, nil
}

func (s *Service) applyGroup(ctx context.Context, changes []plannedChange, refs []recordRef, group []int) (Result, error) {
	var result Result
	err := s.Store.WithHazardTx(ctx, changes[group[0]].hazardID, func(tx Tx) error {
		result = Result{}
		for _, index := range group {
			one, err := s.applyUnlessHeld(ctx, tx, changes[index], refs[index])
			if err != nil {
				return err
			}
			result.add(one)
		}
		return nil
	})
	return result, err
}

// applyEach is the slow path for a group that one bad record rolled back: each record
// gets its own transaction, so only the bad one is parked.
func (s *Service) applyEach(ctx context.Context, changes []plannedChange, refs []recordRef, group []int) (Result, error) {
	var total Result
	for _, index := range group {
		result, err := s.applyInOwnTx(ctx, changes[index], refs[index])
		if err != nil {
			return total, err
		}
		total.add(result)
	}
	return total, nil
}
