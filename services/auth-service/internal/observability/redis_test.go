package observability

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

func runCommand(metrics *Metrics, name string, result error) {
	process := RedisHook{Metrics: metrics}.ProcessHook(func(context.Context, redis.Cmder) error { return result })
	_ = process(context.Background(), redis.NewStatusCmd(context.Background(), name))
}

func scrapeMetrics(metrics *Metrics) string {
	recorder := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return recorder.Body.String()
}

func TestRedisCommandIsCountedAsOutboundCall(t *testing.T) {
	metrics := NewMetrics()

	runCommand(metrics, "hget", nil)

	want := `bnpb_outbound_requests_total{dependency="redis",operation="hget",outcome="ok",service="auth-service"} 1`
	if body := scrapeMetrics(metrics); !strings.Contains(body, want) {
		t.Fatalf("missing %s in\n%s", want, body)
	}
}

func TestFailedRedisCommandIsCountedAsError(t *testing.T) {
	metrics := NewMetrics()

	runCommand(metrics, "evalsha", errors.New("connection refused"))

	want := `bnpb_outbound_requests_total{dependency="redis",operation="evalsha",outcome="error",service="auth-service"} 1`
	if body := scrapeMetrics(metrics); !strings.Contains(body, want) {
		t.Fatalf("missing %s in\n%s", want, body)
	}
}

func TestMissingRedisKeyIsNotCountedAsError(t *testing.T) {
	metrics := NewMetrics()

	runCommand(metrics, "hget", redis.Nil)

	if body := scrapeMetrics(metrics); strings.Contains(body, `outcome="error"`) {
		t.Fatalf("body\n%s", body)
	}
}

func TestRedisCommandDurationIsRecorded(t *testing.T) {
	metrics := NewMetrics()

	runCommand(metrics, "ping", nil)

	want := `bnpb_outbound_request_duration_seconds_count{dependency="redis",operation="ping",service="auth-service"} 1`
	if body := scrapeMetrics(metrics); !strings.Contains(body, want) {
		t.Fatalf("missing %s in\n%s", want, body)
	}
}

func TestRedisPipelineIsCountedOnce(t *testing.T) {
	metrics := NewMetrics()
	pipeline := RedisHook{Metrics: metrics}.ProcessPipelineHook(func(context.Context, []redis.Cmder) error { return nil })

	_ = pipeline(context.Background(), nil)

	want := `bnpb_outbound_requests_total{dependency="redis",operation="pipeline",outcome="ok",service="auth-service"} 1`
	if body := scrapeMetrics(metrics); !strings.Contains(body, want) {
		t.Fatalf("missing %s in\n%s", want, body)
	}
}
