package ingest

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/application/canonicalize"
	"strings"
)

// Reprocess applies a stored unprocessed row again through the same path as live
// messages. The row is recovered when the result Resolves its MessageID.
func (s *Service) Reprocess(ctx context.Context, row Unprocessed) (Result, error) {
	message := Message{ID: row.MessageID, Kind: row.Kind, Source: row.Source, Endpoint: row.Endpoint,
		CorrelationID: row.CorrelationID, ReceivedAt: row.ReceivedAt, Payload: row.Payload,
		Truncation: row.Truncation, Position: row.Position}
	if row.Kind == KindPollResponse && isRecordRow(row.MessageID) {
		return s.reprocessPollRecord(ctx, message)
	}
	if row.Kind == KindContractViolation {
		message.ViolationReason = strings.TrimPrefix(row.Reason, ErrContract.Error()+": ")
	}
	return s.Handle(ctx, message)
}

func isRecordRow(messageID string) bool {
	return strings.Contains(messageID, "#")
}

func (s *Service) reprocessPollRecord(ctx context.Context, message Message) (Result, error) {
	item := canonicalize.DecodeRecord(message.Endpoint, message.Payload, s.Adaptations)
	ref := recordRef{messageID: message.ID, payload: message.Payload, hazardID: item.HazardID, refID: item.RefID}
	switch {
	case item.Err != nil:
		return s.park(ctx, message, item.Err, ref)
	case item.Warning != nil:
		return s.applyWarningInOwnTx(ctx, message, ref, *item.Warning)
	case item.Seismic != nil:
		return s.applyInOwnTx(ctx, s.seismicChange(message, item), ref)
	}
	return s.applyInOwnTx(ctx, s.volcanicChange(message, item), ref)
}
