package observability

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"
)

// Readiness is ready until the process starts draining. It deliberately ignores the
// shards: one dead shard must not take every instance out of the load balancer.
type Readiness struct{ draining atomic.Bool }

// Drain makes /ready fail so the load balancer stops sending new requests.
func (r *Readiness) Drain() { r.draining.Store(true) }

// Handler serves health, readiness, metrics, and the internal API.
func Handler(readiness *Readiness, metrics *Metrics, internal http.Handler, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { reply(w, http.StatusOK, "ok") })
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) {
		if readiness.draining.Load() {
			reply(w, http.StatusServiceUnavailable, "draining")
			return
		}
		reply(w, http.StatusOK, "ready")
	})
	mux.Handle("GET /metrics", metrics.Handler())
	if internal != nil {
		mux.Handle("/internal/", internal)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		mux.ServeHTTP(w, r)
		if r.URL.Path != "/metrics" && r.URL.Path != "/health" && r.URL.Path != "/ready" {
			logger.Info("http_request", "method", r.Method, "path", r.URL.Path, "correlation_id", w.Header().Get("X-Correlation-ID"),
				"trace_id", TraceID(r.Context()), "latency_ms", time.Since(start).Milliseconds())
		}
	})
}

func reply(w http.ResponseWriter, status int, value string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": value})
}
