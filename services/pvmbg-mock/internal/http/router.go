package httpapi

import (
	"example.com/akuanaktehat/pvmbg-mock/internal/config"
	"example.com/akuanaktehat/pvmbg-mock/internal/simulation"
	"example.com/akuanaktehat/pvmbg-mock/internal/store"
	"log/slog"
	"net/http"
)

func New(cfg config.Config, data *store.Memory, state *simulation.State, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	registerHealthRoutes(mux, state)
	registerDataRoutes(mux, dataDeps{
		tokenHash: cfg.TokenHash, delayMin: cfg.DelayMin, delayMax: cfg.DelayMax, data: data, state: state,
	})
	registerAdminRoutes(mux, adminDeps{adminHash: cfg.AdminHash, keyRequired: cfg.AdminKeyRequired, state: state})
	return observe(mux, logger)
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
