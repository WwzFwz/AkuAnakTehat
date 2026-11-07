package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/adapter/kafkaheader"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"example.com/akuanaktehat/aggregator/internal/observability"
	"example.com/akuanaktehat/aggregator/internal/worker/poller"
	"fmt"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"strconv"
	"time"
)

// PollPublisherConfig describes the transactional writer of one source.
type PollPublisherConfig struct {
	Brokers      []string
	Source       string
	Partition    int32
	Instance     string
	TxnTimeout   time.Duration
	ResetBackoff time.Duration
}

// PollPublisher runs poll cycles inside Kafka transactions with the fixed
// transactional.id bnpb-poller-<SOURCE>. Creating it bumps the producer epoch at the
// broker, which fences every earlier leader of the same source.
type PollPublisher struct {
	config PollPublisherConfig
	client *kgo.Client
	broken bool
}

func NewPollPublisher(config PollPublisherConfig) (*PollPublisher, error) {
	publisher := &PollPublisher{config: config}
	return publisher, publisher.connect()
}

func (p *PollPublisher) connect() error {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(p.config.Brokers...),
		kgo.TransactionalID("bnpb-poller-"+p.config.Source),
		kgo.TransactionTimeout(p.config.TxnTimeout),
		kgo.RecordPartitioner(controlAwarePartitioner()),
		kgo.ProducerBatchMaxBytes(kafkaheader.MaxRecordBytes),
		kgo.MaxBufferedRecords(64),
		kgo.DialTimeout(2*time.Second),
		kgo.WithHooks(observability.KafkaHook{}),
	)
	if err != nil {
		return fmt.Errorf("invalid Kafka transactional configuration: %w", err)
	}
	p.client = client
	return nil
}

// RunFenced claims the source, runs cycle, and commits its results atomically.
func (p *PollPublisher) RunFenced(ctx context.Context, cycle poller.Cycle) error {
	if err := p.recoverIfBroken(ctx); err != nil {
		return err
	}
	if err := p.client.BeginTransaction(); err != nil {
		return p.fail(ctx, err)
	}
	if err := p.client.ProduceSync(ctx, p.claimRecord()).FirstErr(); err != nil {
		return p.fail(ctx, err)
	}
	attempts, err := cycle(ctx)
	if err != nil {
		return p.fail(ctx, err)
	}
	records, err := ingestRecords(p.config.Source, attempts)
	if err != nil {
		return p.fail(ctx, err)
	}
	if err = p.client.ProduceSync(ctx, records...).FirstErr(); err != nil {
		return p.fail(ctx, err)
	}
	return p.classify(p.client.EndTransaction(ctx, kgo.TryCommit))
}

func (p *PollPublisher) claimRecord() *kgo.Record {
	claim, _ := json.Marshal(map[string]string{"source": p.config.Source, "instance": p.config.Instance, "claimed_at": kafkaheader.Stamp(time.Now())})
	return &kgo.Record{Topic: kafkaheader.TopicPollControl, Partition: p.config.Partition, Key: []byte("claim:" + p.config.Source), Value: claim}
}

// fail aborts the open transaction. When even the abort fails the client state is
// unknown, so it is rebuilt before the next cycle.
func (p *PollPublisher) fail(ctx context.Context, cause error) error {
	if isFenced(cause) {
		return poller.ErrFenced
	}
	abortCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.config.TxnTimeout)
	defer cancel()
	if err := p.client.AbortBufferedRecords(abortCtx); err != nil {
		p.broken = true
		return cause
	}
	if err := p.client.EndTransaction(abortCtx, kgo.TryAbort); err != nil {
		if isFenced(err) {
			return poller.ErrFenced
		}
		p.broken = true
	}
	return cause
}

func (p *PollPublisher) classify(err error) error {
	if isFenced(err) {
		return poller.ErrFenced
	}
	if err != nil {
		p.broken = true
	}
	return err
}

// recoverIfBroken waits longer than the group session timeout before rebuilding the
// client. A rebuilt client fences any other producer of this source, so it must only
// happen once a stale instance would already have lost the partition.
func (p *PollPublisher) recoverIfBroken(ctx context.Context) error {
	if !p.broken {
		return nil
	}
	timer := time.NewTimer(p.config.ResetBackoff)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	p.client.Close()
	p.broken = false
	return p.connect()
}

func isFenced(err error) bool {
	return errors.Is(err, kerr.ProducerFenced) || errors.Is(err, kerr.InvalidProducerEpoch)
}

// Close releases the client. Its transaction, if any, is aborted by the broker.
func (p *PollPublisher) Close() { p.client.Close() }

func ingestRecords(source string, attempts []poller.Attempt) ([]*kgo.Record, error) {
	records := make([]*kgo.Record, 0, len(attempts))
	for _, attempt := range attempts {
		record, err := ingestRecord(source, attempt)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

func ingestRecord(source string, attempt poller.Attempt) (*kgo.Record, error) {
	id, err := hazard.UUID()
	if err != nil {
		return nil, err
	}
	headers := kafkaheader.Builder{}.Add(kafkaheader.MessageID, id).Add(kafkaheader.Source, source).
		Add(kafkaheader.ReceivedAt, kafkaheader.Stamp(attempt.StartedAt)).
		Add(kafkaheader.CorrelationID, attempt.CorrelationID).Add(kafkaheader.Endpoint, attempt.Endpoint)
	if attempt.Err != nil {
		return statusRecord(source, attempt, headers)
	}
	truncation := attempt.Response.Truncation
	headers = headers.Add(kafkaheader.Kind, "poll_response").Add(kafkaheader.PollPosition, kafkaheader.Stamp(attempt.Position)).
		Add(kafkaheader.ContentType, "application/json")
	if truncation.Truncated {
		headers = headers.Add(kafkaheader.PayloadSize, strconv.FormatInt(truncation.Size, 10)).Add(kafkaheader.PayloadSHA256, truncation.SHA256)
	}
	return &kgo.Record{Topic: kafkaheader.TopicIngestRaw, Key: []byte(source), Value: attempt.Response.Body, Headers: headers}, nil
}

func statusRecord(source string, attempt poller.Attempt, headers kafkaheader.Builder) (*kgo.Record, error) {
	body, err := json.Marshal(map[string]any{"endpoint": attempt.Endpoint, "ok": false, "code": attempt.Err.Error(),
		"attempted_at": kafkaheader.Stamp(attempt.StartedAt)})
	if err != nil {
		return nil, err
	}
	headers = headers.Add(kafkaheader.Kind, "poll_status")
	return &kgo.Record{Topic: kafkaheader.TopicIngestRaw, Key: []byte(source), Value: body, Headers: headers}, nil
}
