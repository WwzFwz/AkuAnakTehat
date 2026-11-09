package httpapi

import (
	"example.com/akuanaktehat/bmkg-mock/internal/auth"
	"example.com/akuanaktehat/bmkg-mock/internal/config"
	"example.com/akuanaktehat/bmkg-mock/internal/observability"
	"example.com/akuanaktehat/bmkg-mock/internal/store"
	"log/slog"
	"net/http"
)

type Dependencies struct {
	Config  config.Config
	Data    *store.Memory
	Metrics *observability.Metrics
	Logger  *slog.Logger
}

func New(deps Dependencies) http.Handler {
	cfg, data := deps.Config, deps.Data
	mux := http.NewServeMux()
	health := func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) }
	mux.HandleFunc("GET /health", health)
	mux.HandleFunc("GET /ready", health)
	mux.Handle("GET /metrics", deps.Metrics.Handler())
	for _, path := range []string{"/seismic-events", "/tsunami-warnings"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			if !auth.Matches(r.Header.Get("X-BMKG-Key"), cfg.KeyHash) {
				failure(w, 401, "invalid BMKG credentials")
				return
			}
			since, err := since(r)
			if err != nil {
				failure(w, 400, "since must be an RFC3339 timestamp")
				return
			}
			if !delay(r.Context(), cfg.FixedDelay) {
				return
			}
			if r.URL.Path == "/seismic-events" {
				writeJSON(w, 200, data.ListSeismicSince(since))
			} else {
				writeJSON(w, 200, data.ListWarningsSince(since))
			}
		})
	}
	return observe(mux, deps.Metrics, deps.Logger)
}
