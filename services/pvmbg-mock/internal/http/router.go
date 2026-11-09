package httpapi

import (
	"example.com/akuanaktehat/pvmbg-mock/internal/config"
	"example.com/akuanaktehat/pvmbg-mock/internal/observability"
	"example.com/akuanaktehat/pvmbg-mock/internal/simulation"
	"example.com/akuanaktehat/pvmbg-mock/internal/store"
	"log/slog"
	"net/http"
)

type Dependencies struct {
	Config  config.Config
	Data    *store.Memory
	State   *simulation.State
	Metrics *observability.Metrics
	Logger  *slog.Logger
}

func New(deps Dependencies) http.Handler {
	cfg := deps.Config
	mux := http.NewServeMux()
	registerHealthRoutes(mux, deps.State)
	mux.Handle("GET /metrics", deps.Metrics.Handler())
	registerDataRoutes(mux, dataDeps{
		tokenHash: cfg.TokenHash, delayMin: cfg.DelayMin, delayMax: cfg.DelayMax, data: deps.Data, state: deps.State,
	})
	registerAdminRoutes(mux, adminDeps{adminHash: cfg.AdminHash, keyRequired: cfg.AdminKeyRequired, state: deps.State})
	return observe(mux, deps.Metrics, deps.Logger)
}

func registerHealthRoutes(mux *http.ServeMux, state *simulation.State) {
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"status": "ok", "simulation": state.Snapshot()})
	})
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		s := state.Snapshot()
		code := 200
		if s.Outage {
			code = 503
		}
		writeJSON(w, code, map[string]any{"ready": !s.Outage, "simulation": s})
	})
}
