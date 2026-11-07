// Package httpapi serves health, readiness, and metrics.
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

// Traffic receives the HTTP metrics of every route.
type Traffic struct {
	Requests *prometheus.CounterVec
	Duration *prometheus.HistogramVec
}

// Handler builds the mux. Readiness checks Kafka only: the feed being down must not
// take the pod out of service, because reconnecting is the pod's job.
func Handler(kafka Pinger, metrics http.Handler, traffic Traffic) http.Handler {
	mux := http.NewServeMux()
	traffic.route(mux, "GET /health", func(w http.ResponseWriter, _ *http.Request) {
		write(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	traffic.route(mux, "GET /ready", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if kafka.Ping(ctx) != nil {
			write(w, http.StatusServiceUnavailable, map[string]string{"error": "kafka_unavailable"})
			return
		}
		write(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	mux.Handle("GET /metrics", metrics)
	return mux
}

func (traffic Traffic) route(mux *http.ServeMux, pattern string, handler http.HandlerFunc) {
	method, path := pattern[:3], pattern[4:]
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		handler(recorder, r)
		traffic.Requests.WithLabelValues(path, method, strconv.Itoa(recorder.status)).Inc()
		traffic.Duration.WithLabelValues(path, method).Observe(time.Since(started).Seconds())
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
