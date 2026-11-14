package kafka

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/adapter/kafkaheader"
	"example.com/akuanaktehat/aggregator/internal/observability"
	"github.com/twmb/franz-go/pkg/kgo"
	"log/slog"
	"sync"
	"time"
)

// ElectionConfig lists the sources in partition order of bnpb.poll.control.v1.
type ElectionConfig struct {
	Brokers        []string
	Sources        []string
	SessionTimeout time.Duration
	// RestartBackoff is how long a leader whose loop ended on its own waits before it
	// starts the loop again. It must exceed SessionTimeout; see leadUntilRevoked.
	RestartBackoff time.Duration
	Logger         *slog.Logger
	OnChange       func(source string, leader bool)
}

// LeadFunc polls source until ctx ends. It is started when this instance gets the
// source's partition and cancelled, then awaited, when the partition is taken away.
type LeadFunc func(ctx context.Context, source string)

// Election makes each Aggregator instance the leader of the sources whose control
// partitions the consumer group assigned to it.
type Election struct {
	config ElectionConfig
	lead   LeadFunc
	client *kgo.Client
	mu     sync.Mutex
	terms  map[string]term
	parent context.Context
}

type term struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func NewElection(config ElectionConfig, lead LeadFunc) *Election {
	return &Election{config: config, lead: lead, terms: map[string]term{}}
}

// Run joins the group and keeps polling, which drives rebalances, until ctx ends.
func (e *Election) Run(ctx context.Context) error {
	e.parent = ctx
	client, err := kgo.NewClient(
		kgo.SeedBrokers(e.config.Brokers...),
		kgo.ConsumerGroup("bnpb-poll-leader"),
		kgo.ConsumeTopics(kafkaheader.TopicPollControl),
		kgo.Balancers(kgo.CooperativeStickyBalancer()),
		kgo.SessionTimeout(e.config.SessionTimeout),
		kgo.HeartbeatInterval(e.config.SessionTimeout/10),
		kgo.FetchIsolationLevel(kgo.ReadCommitted()),
		kgo.DisableAutoCommit(),
		kgo.OnPartitionsAssigned(e.assigned),
		kgo.OnPartitionsRevoked(e.revoked),
		kgo.OnPartitionsLost(e.revoked),
		kgo.WithHooks(observability.KafkaHook{}),
	)
	if err != nil {
		return err
	}
	e.client = client
	defer e.stopAll()
	defer client.Close()
	for ctx.Err() == nil {
		client.PollFetches(ctx)
	}
	return nil
}

func (e *Election) assigned(_ context.Context, _ *kgo.Client, partitions map[string][]int32) {
	for _, partition := range partitions[kafkaheader.TopicPollControl] {
		if int(partition) < len(e.config.Sources) {
			e.start(e.config.Sources[partition])
		}
	}
}

func (e *Election) revoked(_ context.Context, _ *kgo.Client, partitions map[string][]int32) {
	for _, partition := range partitions[kafkaheader.TopicPollControl] {
		if int(partition) < len(e.config.Sources) {
			e.stop(e.config.Sources[partition])
		}
	}
}

func (e *Election) start(source string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, running := e.terms[source]; running {
		return
	}
	ctx, cancel := context.WithCancel(e.parent)
	current := term{cancel: cancel, done: make(chan struct{})}
	e.terms[source] = current
	e.config.Logger.Info("poll_leader_acquired", "source", source)
	e.config.OnChange(source, true)
	go func() {
		defer close(current.done)
		e.leadUntilRevoked(ctx, source)
	}()
}

// leadUntilRevoked starts the leader loop again when it ends while this instance still
// owns the partition, for example after a producer of an older term fenced it. Without
// the restart the group keeps the partition here and nobody polls the source. The
// backoff is longer than the session timeout, so an instance that really lost the
// partition is revoked during the wait instead of fencing the new owner.
func (e *Election) leadUntilRevoked(ctx context.Context, source string) {
	for {
		e.lead(ctx, source)
		if ctx.Err() != nil {
			return
		}
		e.config.Logger.Warn("poll_leader_restarting", "source", source, "after", e.config.RestartBackoff.String())
		timer := time.NewTimer(e.config.RestartBackoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// stop returns only after the leader loop ended, so the next owner never overlaps it.
func (e *Election) stop(source string) {
	e.mu.Lock()
	current, running := e.terms[source]
	delete(e.terms, source)
	e.mu.Unlock()
	if !running {
		return
	}
	current.cancel()
	<-current.done
	e.config.Logger.Info("poll_leader_released", "source", source)
	e.config.OnChange(source, false)
}

func (e *Election) stopAll() {
	for _, source := range e.config.Sources {
		e.stop(source)
	}
}
