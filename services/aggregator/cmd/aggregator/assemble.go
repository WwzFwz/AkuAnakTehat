package main

import (
	"errors"
	httpapi "example.com/akuanaktehat/aggregator/internal/adapter/inbound/http"
	"example.com/akuanaktehat/aggregator/internal/adapter/outbound/kubernetes"
	"example.com/akuanaktehat/aggregator/internal/adapter/outbound/postgres"
	"example.com/akuanaktehat/aggregator/internal/application/analytics"
	"example.com/akuanaktehat/aggregator/internal/application/audit"
	"example.com/akuanaktehat/aggregator/internal/application/canonicalize"
	"example.com/akuanaktehat/aggregator/internal/application/ingest"
	"example.com/akuanaktehat/aggregator/internal/application/query"
	"example.com/akuanaktehat/aggregator/internal/application/unprocessed"
	"example.com/akuanaktehat/aggregator/internal/config"
	"example.com/akuanaktehat/aggregator/internal/observability"
	"example.com/akuanaktehat/aggregator/reference"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// application holds every assembled component of one Aggregator instance.
type application struct {
	cfg         config.Config
	logger      *slog.Logger
	metrics     *observability.Metrics
	readiness   *observability.Readiness
	shards      *postgres.ShardSet
	ingest      *ingest.Service
	unprocessed unprocessed.Service
	api         http.Handler
	relayOwners sync.Map
}

func assemble(cfg config.Config, logger *slog.Logger) (*application, error) {
	metrics := observability.NewMetrics()
	observability.UseMetrics(metrics)
	shards, err := openShards(cfg)
	if err != nil {
		return nil, err
	}
	volcanoes, err := reference.Load()
	if err != nil {
		shards.Close()
		return nil, errors.New("invalid volcano reference")
	}
	adaptations, err := canonicalize.ParseAdaptations(cfg.SchemaAdaptations)
	if err != nil {
		shards.Close()
		return nil, err
	}
	app := &application{cfg: cfg, logger: logger, metrics: metrics, readiness: &observability.Readiness{}, shards: shards}
	app.ingest = &ingest.Service{Store: shards, Volcanoes: volcanoes, Adaptations: adaptations}
	app.unprocessed = unprocessed.Service{Store: &postgres.UnprocessedStore{ShardSet: shards}, Reprocessor: app.ingest,
		PassStart: time.Now()}
	app.api, err = app.internalAPI()
	if err != nil {
		shards.Close()
		return nil, err
	}
	return app, nil
}

func openShards(cfg config.Config) (*postgres.ShardSet, error) {
	configs := make([]postgres.ShardConfig, len(cfg.Shards))
	for i, shard := range cfg.Shards {
		configs[i] = postgres.ShardConfig{PrimaryURL: shard.PrimaryURL, ReplicaURL: shard.ReplicaURL}
	}
	options := postgres.PoolOptions{MaxConns: cfg.PoolSize, StatementTimeout: cfg.DBTimeout, ConnectTimeout: cfg.DBConnectTimeout}
	return postgres.OpenShards(configs, options, postgres.ReadPolicy{UnitTimeout: cfg.UnitReadTimeout})
}

func (app *application) internalAPI() (http.Handler, error) {
	topology, err := app.topology()
	if err != nil {
		return nil, err
	}
	return httpapi.New(httpapi.Config{
		Hazards:   query.Service{Store: app.shards},
		Audit:     audit.Service{Store: app.shards, Topology: topology},
		Ops:       app.unprocessed,
		Analytics: analytics.Service{Store: app.shards},
		Keys:      httpapi.Keys{Internal: app.cfg.InternalKey, Analytics: app.cfg.AnalyticsKey, Audit: app.cfg.AuditToken},
		Timeout:   app.cfg.RequestTimeout,
		Metrics:   app.metrics,
	}), nil
}

// topology reads pod placement in Kubernetes and falls back to one fixed node in Compose.
func (app *application) topology() (audit.Topology, error) {
	if app.cfg.KubernetesNamespace == "" {
		return kubernetes.StaticTopology{Node: app.cfg.TopologyNode}, nil
	}
	return kubernetes.NewPodLocator(app.cfg.KubernetesNamespace, app.cfg.UnitReadTimeout)
}

func (app *application) handler() http.Handler {
	return observability.Handler(app.readiness, app.metrics, app.api, app.logger)
}

func (app *application) ownsRelay(shard string) bool {
	owned, _ := app.relayOwners.Load(shard)
	held, _ := owned.(bool)
	return held
}

func (app *application) close() { app.shards.Close() }
