package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Roles an instance can run. Every instance runs all of them by default; they are
// separate so a role can be switched off while debugging.
const (
	RoleQuery  = "query"
	RoleIngest = "ingest"
	RolePoll   = "poll"
	RoleRelay  = "relay"
	RoleRetry  = "retry"
)

type Source struct {
	URL, Credential   string
	Interval, Timeout time.Duration
}

type Shard struct {
	PrimaryURL, ReplicaURL string
}

type Config struct {
	Addr, InstanceID     string
	Roles                map[string]bool
	Shards               []Shard
	PoolSize             int32
	DBTimeout            time.Duration
	DBConnectTimeout     time.Duration
	UnitReadTimeout      time.Duration
	RequestTimeout       time.Duration
	KafkaBrokers         []string
	PublishTimeout       time.Duration
	BMKG, PVMBG          Source
	Overlap              time.Duration
	BreakerFailures      int
	BreakerCooldown      time.Duration
	LeaderSessionTimeout time.Duration
	PollTxnTimeout       time.Duration
	PollResetBackoff     time.Duration
	IngestRetryBudget    time.Duration
	IngestMaxPoll        int
	CatalogChunk         int
	OutboxInterval       time.Duration
	OutboxRetention      time.Duration
	RetryInterval        time.Duration
	ShutdownDrain        time.Duration
	InternalKey          string
	AnalyticsKey         string
	AuditToken           string
	KubernetesNamespace  string
	TopologyNode         string
	SchemaAdaptations    string
}

// Load reads and validates every setting. Invalid values stop the process at start,
// instead of failing later in the middle of a request.
func Load() (Config, error) {
	r := &reader{}
	c := Config{
		Addr:                env("HTTP_ADDR", ":9000"),
		InstanceID:          env("POD_NAME", hostname()),
		Roles:               roles(env("AGGREGATOR_ROLES", "query,ingest,poll,relay,retry")),
		KafkaBrokers:        r.list("KAFKA_BROKERS", "kafka:9092"),
		InternalKey:         os.Getenv("INTERNAL_KEY"),
		AnalyticsKey:        os.Getenv("ANALYTICS_KEY"),
		AuditToken:          os.Getenv("AUDIT_TOKEN"),
		KubernetesNamespace: os.Getenv("KUBERNETES_NAMESPACE"),
		TopologyNode:        env("TOPOLOGY_NODE", "compose"),
		SchemaAdaptations:   os.Getenv("SCHEMA_ADAPTATIONS"),
	}
	r.durations(&c)
	r.counts(&c)
	c.Shards = r.shards()
	c.BMKG = r.source("BMKG", "http://bmkg-mock:8081", "BMKG_API_KEY")
	c.PVMBG = r.source("PVMBG", "http://pvmbg-mock:8082", "PVMBG_TOKEN")
	c.BMKG.Interval, c.BMKG.Timeout = r.duration("BMKG_POLL_INTERVAL", "2s"), r.duration("BMKG_TIMEOUT", "1s")
	c.PVMBG.Interval, c.PVMBG.Timeout = r.duration("PVMBG_POLL_INTERVAL", "5s"), r.duration("PVMBG_TIMEOUT", "4s")
	if c.InternalKey == "" || c.AnalyticsKey == "" || c.AuditToken == "" {
		r.fail(errors.New("INTERNAL_KEY, ANALYTICS_KEY, and AUDIT_TOKEN are required"))
	}
	return c, r.err
}

func (r *reader) durations(c *Config) {
	c.DBTimeout = r.duration("DB_TIMEOUT", "2s")
	c.DBConnectTimeout = r.duration("DB_CONNECT_TIMEOUT", "1s")
	c.UnitReadTimeout = r.duration("UNIT_READ_TIMEOUT", "1s")
	c.RequestTimeout = r.duration("REQUEST_TIMEOUT", "1500ms")
	c.PublishTimeout = r.duration("KAFKA_PUBLISH_TIMEOUT", "5s")
	c.Overlap = r.duration("POLL_OVERLAP", "120s")
	c.BreakerCooldown = r.duration("BREAKER_COOLDOWN", "10s")
	c.LeaderSessionTimeout = r.duration("LEADER_SESSION_TIMEOUT", "10s")
	c.PollTxnTimeout = r.duration("POLL_TXN_TIMEOUT", "20s")
	c.PollResetBackoff = r.duration("POLL_RESET_BACKOFF", "15s")
	c.IngestRetryBudget = r.duration("INGEST_RETRY_BUDGET", "10s")
	c.OutboxInterval = r.duration("OUTBOX_POLL_INTERVAL", "1s")
	c.OutboxRetention = r.duration("OUTBOX_RETENTION", "24h")
	c.RetryInterval = r.duration("RETRY_INTERVAL", "5s")
	c.ShutdownDrain = r.duration("SHUTDOWN_DRAIN", "5s")
	if c.UnitReadTimeout >= c.RequestTimeout {
		r.fail(errors.New("UNIT_READ_TIMEOUT must be shorter than REQUEST_TIMEOUT"))
	}
	if c.PollResetBackoff <= c.LeaderSessionTimeout {
		r.fail(errors.New("POLL_RESET_BACKOFF must exceed LEADER_SESSION_TIMEOUT"))
	}
}

func (r *reader) counts(c *Config) {
	c.PoolSize = int32(r.integer("DB_POOL_SIZE", "8", 2, 50))
	c.BreakerFailures = r.integer("BREAKER_FAILURES", "3", 1, 100)
	c.IngestMaxPoll = r.integer("INGEST_MAX_POLL", "500", 1, 10000)
	c.CatalogChunk = r.integer("CATALOG_CHUNK", "200", 1, 2000)
}

func (r *reader) shards() []Shard {
	count := r.integer("SHARD_COUNT", "3", 1, 16)
	shards := make([]Shard, count)
	for i := range shards {
		prefix := fmt.Sprintf("SHARD_%d_", i+1)
		shards[i] = Shard{PrimaryURL: os.Getenv(prefix + "DATABASE_URL"), ReplicaURL: os.Getenv(prefix + "REPLICA_URL")}
		if shards[i].PrimaryURL == "" {
			r.fail(errors.New(prefix + "DATABASE_URL is required"))
		}
	}
	return shards
}

func (r *reader) source(name, defaultURL, credentialKey string) Source {
	source := Source{URL: env(name+"_URL", defaultURL), Credential: os.Getenv(credentialKey)}
	parsed, err := url.Parse(source.URL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" {
		r.fail(errors.New("invalid " + name + "_URL"))
	}
	if source.Credential == "" {
		r.fail(errors.New(credentialKey + " is required"))
	}
	return source
}

// reader keeps the first configuration error, so Load reads as a list of settings.
type reader struct{ err error }

func (r *reader) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

func (r *reader) duration(key, fallback string) time.Duration {
	value, err := time.ParseDuration(env(key, fallback))
	if err != nil || value < time.Millisecond || value > 30*24*time.Hour {
		r.fail(errors.New("invalid " + key))
	}
	return value
}

func (r *reader) integer(key, fallback string, low, high int) int {
	value, err := strconv.Atoi(env(key, fallback))
	if err != nil || value < low || value > high {
		r.fail(fmt.Errorf("invalid %s: must be %d to %d", key, low, high))
	}
	return value
}

func (r *reader) list(key, fallback string) []string {
	items := strings.Split(env(key, fallback), ",")
	for i, item := range items {
		items[i] = strings.TrimSpace(item)
		if items[i] == "" {
			r.fail(errors.New("invalid " + key))
		}
	}
	return items
}

func roles(value string) map[string]bool {
	enabled := map[string]bool{}
	for _, role := range strings.Split(value, ",") {
		enabled[strings.TrimSpace(role)] = true
	}
	return enabled
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func hostname() string {
	name, err := os.Hostname()
	if err != nil {
		return "aggregator"
	}
	return name
}
