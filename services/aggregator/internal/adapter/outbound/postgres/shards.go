package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/observability"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"net"
	"time"
)

// ShardConfig names the primary and optional replica of one shard.
type ShardConfig struct {
	PrimaryURL string
	ReplicaURL string
}

// PoolOptions bounds every connection the Aggregator opens to a shard.
type PoolOptions struct {
	MaxConns         int32
	StatementTimeout time.Duration
	ConnectTimeout   time.Duration
}

// Shard is one PostgreSQL primary and its replica. Unit names follow docs/api/audit.md.
type Shard struct {
	Index   int
	Name    string
	Primary *pgxpool.Pool
	Replica *pgxpool.Pool
}

// ShardSet owns the pools of every shard and decides which shard holds a key.
type ShardSet struct {
	Shards      []*Shard
	Timeout     time.Duration
	ReadPolicy  ReadPolicy
	unreachable unreachableCopies
}

// OpenShards creates lazy pools, so the Aggregator starts even while a shard is down.
func OpenShards(configs []ShardConfig, options PoolOptions, policy ReadPolicy) (*ShardSet, error) {
	set := &ShardSet{Timeout: options.StatementTimeout, ReadPolicy: policy}
	for i, config := range configs {
		shard, err := openShard(i, config, options)
		if err != nil {
			set.Close()
			return nil, err
		}
		set.Shards = append(set.Shards, shard)
	}
	if len(set.Shards) == 0 {
		return nil, errors.New("no shard configured")
	}
	return set, nil
}

func openShard(index int, config ShardConfig, options PoolOptions) (*Shard, error) {
	shard := &Shard{Index: index, Name: fmt.Sprintf("shard-%d", index+1)}
	var err error
	if shard.Primary, err = openPool(config.PrimaryURL, options); err != nil {
		return nil, fmt.Errorf("%s primary: %w", shard.Name, err)
	}
	if config.ReplicaURL == "" {
		return shard, nil
	}
	if shard.Replica, err = openPool(config.ReplicaURL, options); err != nil {
		shard.Primary.Close()
		return nil, fmt.Errorf("%s replica: %w", shard.Name, err)
	}
	return shard, nil
}

// openPool keeps TCP keepalives short so a frozen peer is noticed in seconds, not hours.
func openPool(dsn string, options PoolOptions) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("invalid database configuration")
	}
	cfg.MaxConns = options.MaxConns
	cfg.MinConns = 0
	cfg.HealthCheckPeriod = 5 * time.Second
	cfg.ConnConfig.ConnectTimeout = options.ConnectTimeout
	cfg.ConnConfig.Tracer = observability.PostgresTracer{}
	cfg.ConnConfig.DialFunc = keepAliveDialer(options.ConnectTimeout).DialContext
	params := cfg.ConnConfig.RuntimeParams
	params["statement_timeout"] = fmt.Sprint(options.StatementTimeout.Milliseconds())
	params["idle_in_transaction_session_timeout"] = fmt.Sprint(options.StatementTimeout.Milliseconds() * 2)
	params["lock_timeout"] = fmt.Sprint(options.StatementTimeout.Milliseconds())
	return pgxpool.NewWithConfig(context.Background(), cfg)
}

func keepAliveDialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: 5 * time.Second, Interval: 2 * time.Second, Count: 3}}
}

// Close releases every pool.
func (s *ShardSet) Close() {
	for _, shard := range s.Shards {
		shard.Primary.Close()
		if shard.Replica != nil {
			shard.Replica.Close()
		}
	}
}

// ShardFor returns the shard that owns key. The hash spreads keys evenly whatever
// their geography, so a dense earthquake belt does not overload one shard.
func (s *ShardSet) ShardFor(key string) *Shard {
	sum := sha256.Sum256([]byte(key))
	return s.Shards[binary.BigEndian.Uint64(sum[:8])%uint64(len(s.Shards))]
}

// GroupByUnit groups positions of hazardIDs by owning shard, keeping input order inside each group.
func (s *ShardSet) GroupByUnit(hazardIDs []string) [][]int {
	byShard := make([][]int, len(s.Shards))
	for i, id := range hazardIDs {
		shard := s.ShardFor(id).Index
		byShard[shard] = append(byShard[shard], i)
	}
	var groups [][]int
	for _, group := range byShard {
		if len(group) > 0 {
			groups = append(groups, group)
		}
	}
	return groups
}

// preferredOrder lists the shard owning key first, then the others, for writes
// that may land anywhere when their own shard is down.
func (s *ShardSet) preferredOrder(key string) []*Shard {
	first := s.ShardFor(key)
	order := []*Shard{first}
	for _, shard := range s.Shards {
		if shard != first {
			order = append(order, shard)
		}
	}
	return order
}
