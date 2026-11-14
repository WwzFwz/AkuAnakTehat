package main

import (
	"context"
	"errors"
	kafkain "example.com/akuanaktehat/aggregator/internal/adapter/inbound/kafka"
	"example.com/akuanaktehat/aggregator/internal/adapter/kafkaheader"
	kafkaout "example.com/akuanaktehat/aggregator/internal/adapter/outbound/kafka"
	"example.com/akuanaktehat/aggregator/internal/adapter/outbound/postgres"
	"example.com/akuanaktehat/aggregator/internal/adapter/outbound/sourcehttp"
	"example.com/akuanaktehat/aggregator/internal/application/canonicalize"
	ingestapp "example.com/akuanaktehat/aggregator/internal/application/ingest"
	"example.com/akuanaktehat/aggregator/internal/config"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"example.com/akuanaktehat/aggregator/internal/observability"
	ingestworker "example.com/akuanaktehat/aggregator/internal/worker/ingest"
	"example.com/akuanaktehat/aggregator/internal/worker/outbox"
	"example.com/akuanaktehat/aggregator/internal/worker/poller"
	"example.com/akuanaktehat/aggregator/internal/worker/retry"
	"sync"
	"time"
)

// pollSources is the partition order of bnpb.poll.control.v1.
var pollSources = []string{hazard.SourceBMKG, hazard.SourcePVMBG}

// startRoles launches every enabled background role. A role that cannot start is
// logged and retried by its own loop, so one broken dependency never stops the
// HTTP API of this instance.
func (app *application) startRoles(ctx context.Context) *sync.WaitGroup {
	var roles sync.WaitGroup
	launch := func(run func(context.Context)) {
		roles.Add(1)
		go func() {
			defer roles.Done()
			run(ctx)
		}()
	}
	launch((&postgres.Monitor{Shards: app.shards, Metrics: app.metrics, OwnsRelay: app.ownsRelay, Interval: 15 * time.Second}).Run)
	enabled := app.cfg.Roles
	if enabled[config.RoleIngest] {
		launch(app.runIngest)
	}
	if enabled[config.RolePoll] {
		launch(app.runElection)
	}
	if enabled[config.RoleRelay] {
		for _, shard := range app.shards.Shards {
			launch(app.relayFor(shard))
		}
	}
	if enabled[config.RoleRetry] {
		launch((&retry.Worker{Retrier: app.unprocessed, Interval: app.cfg.RetryInterval, Logger: app.logger}).Run)
	}
	return &roles
}

func (app *application) runIngest(ctx context.Context) {
	stream, err := kafkain.NewIngestStream(kafkain.IngestStreamConfig{Brokers: app.cfg.KafkaBrokers,
		SessionTimeout: app.cfg.LeaderSessionTimeout, MaxPollRecords: app.cfg.IngestMaxPoll})
	if err != nil {
		app.logger.Error("ingest_not_started", "reason", err.Error())
		return
	}
	defer stream.Close()
	worker := &ingestworker.Worker{Stream: stream, Handler: app.ingest, RetryBudget: app.cfg.IngestRetryBudget,
		CatalogChunk: app.cfg.CatalogChunk, Logger: app.logger, Observe: app.observeIngest}
	worker.Run(ctx)
}

func (app *application) observeIngest(message ingestapp.Message, result ingestapp.Result, _ time.Duration) {
	counts := map[string]int{"stored": result.Stored, "unchanged": result.Unchanged, "stale": result.Stale,
		"unprocessed": result.Unprocessed, "held": result.Held}
	for outcome, n := range counts {
		if n > 0 {
			app.metrics.IngestRecords.WithLabelValues(message.Kind, message.Source, outcome).Add(float64(n))
		}
	}
	if len(result.UnknownFields) > 0 {
		// Fields added by a source are accepted into attributes; the log makes the drift visible.
		app.logger.Info("schema_drift", "endpoint", message.Endpoint, "fields", result.UnknownFields, "correlation_id", message.CorrelationID)
	}
	if result.Stored > 0 && !message.ReceivedAt.IsZero() {
		app.metrics.IngestLag.WithLabelValues(message.Kind, message.Source).Observe(time.Since(message.ReceivedAt).Seconds())
	}
}

func (app *application) runElection(ctx context.Context) {
	onChange := func(source string, leader bool) {
		app.metrics.PollLeader.WithLabelValues(source).Set(observability.Bool(leader))
	}
	election := kafkain.NewElection(kafkain.ElectionConfig{Brokers: app.cfg.KafkaBrokers, Sources: pollSources,
		SessionTimeout: app.cfg.LeaderSessionTimeout, RestartBackoff: app.cfg.PollResetBackoff, Logger: app.logger,
		OnChange: onChange}, app.lead)
	if err := election.Run(ctx); err != nil {
		app.logger.Error("election_not_started", "reason", err.Error())
	}
}

// lead polls one source for as long as this instance owns its control partition.
func (app *application) lead(ctx context.Context, source string) {
	publisher, err := kafkaout.NewPollPublisher(kafkaout.PollPublisherConfig{Brokers: app.cfg.KafkaBrokers, Source: source,
		Partition: partitionOf(source), Instance: app.cfg.InstanceID, TxnTimeout: app.cfg.PollTxnTimeout, ResetBackoff: app.cfg.PollResetBackoff})
	if err != nil {
		app.logger.Error("poll_publisher_not_started", "source", source, "reason", err.Error())
		return
	}
	worker := app.pollWorker(source, publisher)
	if err = worker.Run(ctx); errors.Is(err, poller.ErrFenced) {
		app.metrics.PollFenced.WithLabelValues(source).Inc()
	}
}

func (app *application) pollWorker(source string, publisher poller.FencedPublisher) *poller.Worker {
	settings, endpoints := app.cfg.BMKG, app.bmkgEndpoints()
	if source == hazard.SourcePVMBG {
		settings, endpoints = app.cfg.PVMBG, app.pvmbgEndpoints()
	}
	observe := func(source, outcome string) { app.metrics.PollCycles.WithLabelValues(source, outcome).Inc() }
	return &poller.Worker{Source: source, Endpoints: endpoints, Publisher: publisher, Positions: app.shards,
		Interval: settings.Interval, Overlap: app.cfg.Overlap, Logger: app.logger, Observe: observe}
}

func (app *application) bmkgEndpoints() []*poller.Endpoint {
	client := sourcehttp.New(sourcehttp.Config{Name: "bmkg", BaseURL: app.cfg.BMKG.URL, Header: "X-BMKG-Key",
		Credential: app.cfg.BMKG.Credential, Timeout: app.cfg.BMKG.Timeout})
	return []*poller.Endpoint{
		app.endpoint(canonicalize.SeismicEndpoint, client.Endpoint("/seismic-events")),
		app.endpoint(canonicalize.WarningEndpoint, client.Endpoint("/tsunami-warnings")),
	}
}

func (app *application) pvmbgEndpoints() []*poller.Endpoint {
	client := sourcehttp.New(sourcehttp.Config{Name: "pvmbg", BaseURL: app.cfg.PVMBG.URL, Header: "Authorization",
		Credential: "Bearer " + app.cfg.PVMBG.Credential, Timeout: app.cfg.PVMBG.Timeout})
	return []*poller.Endpoint{app.endpoint(canonicalize.VolcanicEndpoint, client.Endpoint("/volcanic-reports"))}
}

func (app *application) endpoint(name string, fetch poller.FetchFunc) *poller.Endpoint {
	return &poller.Endpoint{Name: name, Fetch: fetch, Breaker: poller.Breaker{Threshold: app.cfg.BreakerFailures, Cooldown: app.cfg.BreakerCooldown}}
}

func (app *application) relayFor(shard *postgres.Shard) func(context.Context) {
	return func(ctx context.Context) {
		producer, err := kafkaout.New(app.cfg.KafkaBrokers, kafkaheader.TopicHazardEvents, app.cfg.PublishTimeout)
		if err != nil {
			app.logger.Error("relay_not_started", "unit", shard.Name, "reason", err.Error())
			return
		}
		defer producer.Close()
		store := &postgres.ShardOutbox{Shard: shard, Timeout: app.cfg.DBTimeout}
		relay := &outbox.Relay{Store: store, Publisher: producer, Interval: app.cfg.OutboxInterval,
			Retention: app.cfg.OutboxRetention, BatchSize: 100, Logger: app.logger}
		lease := &postgres.RelayLease{Shard: shard, Timeout: app.cfg.DBTimeout}
		relay.RunAsOwner(ctx, lease, app.recordRelayOwner)
	}
}

func (app *application) recordRelayOwner(shard string, owned bool) {
	app.relayOwners.Store(shard, owned)
	app.metrics.OutboxOwner.WithLabelValues(shard).Set(observability.Bool(owned))
}

func partitionOf(source string) int32 {
	for i, candidate := range pollSources {
		if candidate == source {
			return int32(i)
		}
	}
	return 0
}
