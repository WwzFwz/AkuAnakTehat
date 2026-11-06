package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/canonicalize"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"fmt"
	"time"
)

// Unprocessed statuses, as listed in docs/api/ops.md.
const (
	StatusRetrying  = "retrying"
	StatusParked    = "parked"
	StatusRecovered = "recovered"
)

// Reason codes that do not come from the decoder.
var (
	ErrUnknownKind   = errors.New("unknown_kind")
	ErrContract      = errors.New("contract_violation")
	ErrStorage       = errors.New("storage_unavailable")
	ErrHeldBehind    = errors.New("held_behind")
	ErrEventTooLarge = errors.New("event_too_large")
)

// Unprocessed is a message, or one record of a message, that could not be applied.
type Unprocessed struct {
	MessageID     string
	Kind          string
	Source        string
	Endpoint      string
	CorrelationID string
	HazardID      string
	RefID         string
	ReceivedAt    time.Time
	Reason        string
	Status        string
	Retryable     bool
	Payload       []byte
	Truncation    Truncation
	Position      Position
	NextAttemptAt *time.Time
}

// IsRetryable separates failures that may pass on retry from those that need a system change.
func IsRetryable(err error) bool {
	return errors.Is(err, ErrStorage) || errors.Is(err, ErrHeldBehind)
}

// newUnprocessed describes the whole message, or the one record that record points at.
func newUnprocessed(message Message, failure error, record recordRef) Unprocessed {
	row := Unprocessed{
		MessageID: message.ID, Kind: message.Kind, Source: message.Source, Endpoint: message.Endpoint,
		CorrelationID: message.CorrelationID, ReceivedAt: message.ReceivedAt, Reason: failure.Error(),
		Status: StatusParked, Payload: message.Payload, Truncation: message.Truncation, Position: message.Position,
		HazardID: record.hazardID, RefID: record.refID,
	}
	if record.payload != nil {
		row.MessageID = record.messageID
		row.Payload = record.payload
		row.Truncation = Truncation{}
	}
	if IsRetryable(failure) {
		row.Status, row.Retryable = StatusRetrying, true
	}
	if !row.Truncation.Truncated {
		row.Truncation.Size = int64(len(row.Payload))
		row.Truncation.SHA256 = digest(row.Payload)
	}
	return row
}

// recordRef points at one record inside a message. The zero value means the whole message.
type recordRef struct {
	messageID string
	payload   []byte
	hazardID  string
	refID     string
}

func refOf(message Message, item canonicalize.Item) recordRef {
	return recordRef{messageID: RecordMessageID(message.ID, item.Index), payload: item.Raw, hazardID: item.HazardID, refID: item.RefID}
}

// RecordMessageID names one record of a multi-record message, per docs/api/ops.md.
func RecordMessageID(messageID string, index int) string {
	return fmt.Sprintf("%s#%d", messageID, index)
}

func digest(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// park stores a record that cannot be applied, and holds later records of the same
// hazard behind it so that reprocessing keeps their order.
func (s *Service) park(ctx context.Context, message Message, failure error, record recordRef) (Result, error) {
	row := newUnprocessed(message, failure, record)
	result := Result{Unprocessed: 1, Unresolved: []string{row.MessageID}}
	if record.hazardID == "" {
		return result, s.Store.SaveUnprocessed(ctx, row)
	}
	err := s.Store.WithHazardTx(ctx, record.hazardID, func(tx Tx) error {
		saved, err := saveOnce(ctx, tx, row)
		if err != nil {
			return err
		}
		result.Unresolved = []string{saved}
		return holdUnlessHeld(ctx, tx, record.hazardID, saved)
	})
	if err != nil && ctx.Err() == nil {
		return result, s.Store.SaveUnprocessed(ctx, row)
	}
	return result, err
}

// saveOnce stores row unless an open row already holds the same bytes for the same
// hazard. Polling overlaps, so a stuck record is fetched again every cycle; without
// this each fetch would add another copy. It returns the name of the stored row.
func saveOnce(ctx context.Context, tx Tx, row Unprocessed) (string, error) {
	existing, found, err := tx.OpenRowFor(ctx, row.HazardID, row.Truncation.SHA256)
	if err != nil {
		return "", err
	}
	if found && existing != row.MessageID {
		return existing, nil
	}
	return row.MessageID, tx.SaveUnprocessed(ctx, row)
}

func holdUnlessHeld(ctx context.Context, tx Tx, hazardID, messageID string) error {
	if _, held, err := tx.HeldBy(ctx, hazardID); err != nil || held {
		return err
	}
	return tx.Hold(ctx, hazardID, messageID)
}

// Divert stores a message whose unit kept failing, so the stream can move on.
// The retrier applies it later in received order.
func (s *Service) Divert(ctx context.Context, message Message, cause error) error {
	row := newUnprocessed(message, fmt.Errorf("%w: %v", ErrStorage, conciseCause(cause)), recordRef{})
	next := time.Now().UTC().Add(FirstRetryDelay)
	row.NextAttemptAt = &next
	if key := message.routingHazard(); key != "" {
		row.HazardID = key
	}
	return s.Store.SaveUnprocessed(ctx, row)
}

// FirstRetryDelay is the first backoff step for retrying messages.
const FirstRetryDelay = 5 * time.Second

func conciseCause(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "batas waktu penyimpanan habis"
	}
	return "unit penyimpanan tidak menjawab"
}

func (m Message) routingHazard() string {
	switch m.Kind {
	case KindCanonicalHazard:
		return canonicalize.DecodeCanonical(m.Payload).HazardID
	case KindCatalogRecord:
		return canonicalize.DecodeRecord(canonicalize.SeismicEndpoint, m.Payload, nil).HazardID
	}
	return ""
}

func eventTooLarge(err error) error {
	if errors.Is(err, hazard.ErrEventTooLarge) {
		return fmt.Errorf("%w: envelope melebihi %d byte", ErrEventTooLarge, hazard.MaxEventBytes)
	}
	return nil
}
