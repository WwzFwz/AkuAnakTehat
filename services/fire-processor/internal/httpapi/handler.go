// Package httpapi serves health, readiness, metrics, and the fire statistics.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Pinger reports whether a dependency answers.
type Pinger interface{ Ping(context.Context) error }

// Deps are what the endpoints read.
type Deps struct {
	Ready    []Pinger
	Metrics  http.Handler
	Stats    func(context.Context) (any, error)
	Requests *prometheus.CounterVec
	Duration *prometheus.HistogramVec
}

// Handler builds the mux. /stats reports the single and late detection counts the
// specification asks to be reported.
func Handler(deps Deps) http.Handler {
	mux := http.NewServeMux()
	deps.route(mux, "GET /health", func(w http.ResponseWriter, _ *http.Request) {
		write(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	deps.route(mux, "GET /ready", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		for _, dependency := range deps.Ready {
			if dependency.Ping(ctx) != nil {
				write(w, http.StatusServiceUnavailable, map[string]string{"error": "dependency_unavailable"})
				return
			}
		}
		write(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	deps.route(mux, "GET /stats", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		stats, err := deps.Stats(ctx)
		if err != nil {
			write(w, http.StatusServiceUnavailable, map[string]string{"error": "store_unavailable"})
			return
		}
		write(w, http.StatusOK, stats)
	})
	mux.Handle("GET /metrics", deps.Metrics)
	return mux
}

func (deps Deps) route(mux *http.ServeMux, pattern string, handler http.HandlerFunc) {
	method, path := pattern[:3], pattern[4:]
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		handler(recorder, r)
		deps.Requests.WithLabelValues(path, method, strconv.Itoa(recorder.status)).Inc()
		deps.Duration.WithLabelValues(path, method).Observe(time.Since(started).Seconds())
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

func write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
