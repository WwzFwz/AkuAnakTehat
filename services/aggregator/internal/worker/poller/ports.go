package poller

import (
	"context"
	"errors"
	"time"
)

// ErrFenced means a newer leader owns the source. The instance stops polling it.
var ErrFenced = errors.New("poller: instance fenced")

// Response is one successful fetch of one endpoint.
type Response struct {
	Body       []byte
	ServerTime time.Time
	Truncation Truncation
}

// Truncation describes a body that was too large to forward whole.
type Truncation struct {
	Truncated bool
	Size      int64
	SHA256    string
}

// FetchFunc calls a source endpoint for records changed since the given time.
type FetchFunc func(ctx context.Context, since time.Time, correlationID string) (Response, error)

// Attempt is the outcome of fetching one endpoint in one cycle.
type Attempt struct {
	Endpoint      string
	CorrelationID string
	StartedAt     time.Time
	Response      Response
	Err           error
	Position      time.Time
}

// Cycle fetches every endpoint of a source once.
type Cycle func(ctx context.Context) ([]Attempt, error)

// FencedPublisher runs one cycle inside one Kafka transaction that is fenced by the
// broker: if a newer leader exists, the cycle never runs or its results never commit.
type FencedPublisher interface {
	RunFenced(ctx context.Context, cycle Cycle) error
	Close()
}

// Positions returns the stored poll position of an endpoint, if any.
type Positions interface {
	PollPosition(ctx context.Context, endpoint string) (time.Time, bool, error)
}
