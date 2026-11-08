// Package critical consumes bnpb.coastal.critical.v1, the fast path that carries
// critical Sensor Pantai events straight from sensor-adapter, bypassing PostgreSQL.
package critical

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"

	"example.com/akuanaktehat/notifier/internal/alerts"
	"example.com/akuanaktehat/notifier/internal/contract"
	"example.com/akuanaktehat/notifier/internal/dlq"
	"example.com/akuanaktehat/notifier/internal/observability"
	"example.com/akuanaktehat/notifier/internal/offsets"
)

// Settings name the topic, group, and DLQ, and the collaborators of the consumer.
type Settings struct {
	Brokers  []string
	Topic    string
	Group    string
	DLQ      string
	Raiser   Raiser
	Offsets  offsets.Store
	Logger   *slog.Logger
	Consumed func(outcome string, count int)
}

// Raiser stores and announces an alert.
type Raiser interface {
	Raise(ctx context.Context, a alerts.Alert, correlationID string) (bool, error)
}

// Consumer stores the next offset in SQLite only after the alert row is stored, so a
// crash replays the record and the UNIQUE row absorbs the repeat: no critical event
// is lost. Assigned partitions resume from SQLite, so a lost file replays the topic.
type Consumer struct {
	client   *kgo.Client
	settings Settings
	raiser   Raiser
	logger   *slog.Logger
	consumed func(outcome string, count int)
}

// New joins the group with read_committed and manual commits.
func New(settings Settings) (*Consumer, error) {
	client, err := kgo.NewClient(offsets.Adjust(settings.Offsets), kgo.SeedBrokers(settings.Brokers...), kgo.ConsumerGroup(settings.Group),
		kgo.ConsumeTopics(settings.Topic), kgo.DisableAutoCommit(), kgo.FetchIsolationLevel(kgo.ReadCommitted()),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()), kgo.BlockRebalanceOnPoll(), kgo.FetchMaxWait(500*time.Millisecond),
		kgo.RequiredAcks(kgo.AllISRAcks()), kgo.SessionTimeout(10*time.Second), kgo.DialTimeout(3*time.Second))
	if err != nil {
		return nil, err
	}
	return &Consumer{client: client, settings: settings, raiser: settings.Raiser, logger: settings.Logger,
		consumed: settings.Consumed}, nil
}

// Run returns on a storage, DLQ, or commit failure; the pod restarts and replays.
func (c *Consumer) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		fetches := c.client.PollRecords(ctx, 100)
		if ctx.Err() != nil {
			c.client.AllowRebalance()
			return ctx.Err()
		}
		err := c.handle(ctx, fetches)
		c.client.AllowRebalance()
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (c *Consumer) handle(ctx context.Context, fetches kgo.Fetches) error {
	if err := fetches.Err0(); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	records := fetches.Records()
	for _, record := range records {
		if err := c.apply(ctx, record); err != nil {
			return err
		}
	}
	if len(records) == 0 {
		return nil
	}
	c.consumed("ok", len(records))
	commitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return c.client.CommitRecords(commitCtx, records...)
}

func (c *Consumer) apply(ctx context.Context, record *kgo.Record) error {
	ctx, span := observability.StartSpan(observability.WithTraceParent(ctx, header(record, "traceparent")),
		"kafka.consume "+c.settings.Topic, attribute.String("bnpb.correlation_id", header(record, "correlation_id")),
		attribute.String("bnpb.hazard_id", string(record.Key)), attribute.String("bnpb.source", "SENSOR_PANTAI"))
	defer span.End()
	err := c.raise(ctx, record)
	if err == nil {
		err = c.settings.Offsets.SaveOffset(ctx, offsets.Of(record))
	}
	return err
}

// raise stores the alert, or sends a record that is not a critical event to the DLQ.
func (c *Consumer) raise(ctx context.Context, record *kgo.Record) error {
	hazard, err := contract.DecodeCanonical(record.Key, record.Value)
	if err != nil {
		c.consumed("error", 1)
		return c.deadLetter(ctx, record)
	}
	alert := alerts.Alert{HazardID: hazard.HazardID, Severity: hazard.Severity, Path: alerts.PathCritical,
		ReceivedAt: receivedAt(record), Hazard: hazard.Raw}
	for attempt := 1; ; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, err = c.raiser.Raise(attemptCtx, alert, header(record, "correlation_id"))
		cancel()
		if err == nil || attempt == 3 || ctx.Err() != nil {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (c *Consumer) deadLetter(ctx context.Context, record *kgo.Record) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := c.client.ProduceSync(ctx, dlq.Record(record, c.settings.DLQ, c.settings.Group, "invalid_event", 1)).FirstErr()
	c.logger.Warn("critical_dead_lettered", "offset", record.Offset, "partition", record.Partition,
		"correlation_id", header(record, "correlation_id"))
	return err
}

// receivedAt is when sensor-adapter received the data, the start of the 5 second budget.
func receivedAt(record *kgo.Record) time.Time {
	if at, err := time.Parse(time.RFC3339Nano, header(record, "received_at")); err == nil {
		return at
	}
	return record.Timestamp
}

func header(record *kgo.Record, key string) string {
	for _, h := range record.Headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}

// Ping reports whether a broker answers.
func (c *Consumer) Ping(ctx context.Context) error { return c.client.Ping(ctx) }

// Close leaves the group.
func (c *Consumer) Close() { c.client.Close() }
