package ingest

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/application/canonicalize"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"fmt"
	"time"
)

// Service turns ingest messages into stored HazardEvents, field reports, and statuses.
// A returned error is always transient: the caller retries the same message, and
// every step is idempotent, so a retry never duplicates data.
type Service struct {
	Store       Store
	Volcanoes   map[string]canonicalize.Volcano
	Adaptations canonicalize.Adaptations
}

// Envelope is the event written to the outbox, as documented in docs/api/hazard-event.md.
type Envelope struct {
	SchemaVersion int          `json:"schema_version"`
	EventID       string       `json:"event_id"`
	EventType     string       `json:"event_type"`
	HazardID      string       `json:"hazard_id"`
	Version       int64        `json:"version"`
	CorrelationID string       `json:"correlation_id"`
	PublishedAt   time.Time    `json:"published_at"`
	Hazard        hazard.Event `json:"hazard"`
}

// Handle applies one message.
func (s *Service) Handle(ctx context.Context, message Message) (Result, error) {
	switch message.Kind {
	case KindPollResponse:
		return s.handlePollResponse(ctx, message)
	case KindPollStatus:
		return s.handlePollStatus(ctx, message)
	case KindSourceStatus:
		return s.handleSourceStatus(ctx, message)
	case KindCanonicalHazard:
		return s.handleCanonical(ctx, message)
	case KindCatalogRecord:
		return s.HandleCatalog(ctx, []Message{message})
	case KindFieldReport:
		return s.handleFieldReport(ctx, message)
	case KindContractViolation:
		return s.park(ctx, message, fmt.Errorf("%w: %s", ErrContract, message.ViolationReason), recordRef{})
	}
	return s.park(ctx, message, fmt.Errorf("%w: '%s'", ErrUnknownKind, message.Kind), recordRef{})
}

func (s *Service) handleCanonical(ctx context.Context, message Message) (Result, error) {
	item := canonicalize.DecodeCanonical(message.Payload)
	if item.Err != nil {
		return s.park(ctx, message, item.Err, recordRef{hazardID: item.HazardID, refID: item.RefID})
	}
	event := *item.Canonical
	change := plannedChange{message: message, hazardID: item.HazardID, publish: true, build: fixedEvent(event)}
	return s.applyInOwnTx(ctx, change, recordRef{hazardID: item.HazardID, refID: item.RefID})
}
