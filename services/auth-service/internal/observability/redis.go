package observability

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	"net"
	"time"
)

// RedisHook logs and counts every Redis connection, command, and pipeline.
type RedisHook struct {
	Metrics *Metrics
}

func (h RedisHook) DialHook(next redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		start := time.Now()
		conn, err := next(ctx, network, addr)
		h.record(ctx, "connect", start, err)
		return conn, err
	}
}
func (h RedisHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		start := time.Now()
		err := next(ctx, cmd)
		h.record(ctx, cmd.Name(), start, err)
		return err
	}
}
func (h RedisHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		start := time.Now()
		err := next(ctx, cmds)
		h.record(ctx, "pipeline", start, err)
		return err
	}
}

// record ignores redis.Nil, which only means a key is absent, so a lookup of an
// unknown refresh token is not counted as a failed call.
func (h RedisHook) record(ctx context.Context, op string, start time.Time, err error) {
	if errors.Is(err, redis.Nil) {
		err = nil
	}
	elapsed := time.Since(start)
	h.Metrics.ObserveRedis(op, elapsed, err)
	id := ID(ctx)
	if id == "" {
		id = "redis-background"
	}
	Logger().Info("outbound_call", "dependency", "redis", "operation", op, "correlation_id", id, "trace_id", TraceID(ctx),
		"latency_ms", float64(elapsed.Microseconds())/1000, "ok", err == nil)
}
