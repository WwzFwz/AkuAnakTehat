package observability

import (
	"encoding/json"
	"net/http"
)

// WithServiceRoutes serves health, readiness, and metrics next to app. Readiness never
// asks the Aggregator: a slow or restarting Aggregator must not take the dashboard
// out of the Service, because the page itself explains when numbers are missing.
func WithServiceRoutes(metrics *Metrics, app http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { reply(w, "ok") })
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) { reply(w, "ready") })
	mux.Handle("GET /metrics", metrics.Handler())
	mux.Handle("/", app)
	return mux
}

func reply(w http.ResponseWriter, status string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": status})
}
