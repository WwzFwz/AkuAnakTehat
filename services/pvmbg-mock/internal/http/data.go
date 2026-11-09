package httpapi

import (
	"encoding/json"
	"example.com/akuanaktehat/pvmbg-mock/internal/auth"
	"example.com/akuanaktehat/pvmbg-mock/internal/breaking"
	"example.com/akuanaktehat/pvmbg-mock/internal/simulation"
	"example.com/akuanaktehat/pvmbg-mock/internal/store"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"
)

const tokenPrefix = "pvmbg_"

type dataDeps struct {
	tokenHash          string
	delayMin, delayMax time.Duration
	data               *store.Memory
	state              *simulation.State
}

func registerDataRoutes(mux *http.ServeMux, deps dataDeps) {
	mux.HandleFunc("GET /volcanic-reports", deps.reports)
}

func (d dataDeps) reports(w http.ResponseWriter, r *http.Request) {
	if !validDataToken(r, d.tokenHash) {
		failure(w, 401, "invalid PVMBG credentials")
		return
	}
	from, err := since(r)
	if err != nil {
		failure(w, 400, "since must be an RFC3339 timestamp")
		return
	}
	if !d.waitForDelay(w, r) {
		return
	}
	writeReports(w, d.data.ListReportsSince(from), d.state.Snapshot().BreakingMode)
}

func validDataToken(r *http.Request, tokenHash string) bool {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && strings.HasPrefix(token, tokenPrefix) && len(token) > len(tokenPrefix) && auth.Matches(token, tokenHash)
}

// waitForDelay holds the request for the simulated delay. Admin changes wake it at once,
// so an outage that starts during the delay also applies to this request.
func (d dataDeps) waitForDelay(w http.ResponseWriter, r *http.Request) bool {
	timer := time.NewTimer(d.randomDelay())
	defer timer.Stop()
	for {
		s, changed := d.state.Watch()
		if s.Outage && !available(w, r, d.state) {
			return false
		}
		select {
		case <-r.Context().Done():
			return false
		case <-changed:
		case <-timer.C:
			return available(w, r, d.state)
		}
	}
}

func (d dataDeps) randomDelay() time.Duration {
	if d.delayMax <= d.delayMin {
		return d.delayMin
	}
	return d.delayMin + time.Duration(rand.Int64N(int64(d.delayMax-d.delayMin)+1))
}

// available waits out a hang outage and answers 503 during an error outage.
func available(w http.ResponseWriter, r *http.Request, state *simulation.State) bool {
	for {
		s, changed := state.Watch()
		if !s.Outage {
			return true
		}
		if s.Mode == "error" {
			failure(w, 503, "simulated PVMBG outage")
			return false
		}
		select {
		case <-r.Context().Done():
			return false
		case <-changed:
		}
	}
}

// writeReports sends the reports, broken as the admin asked. A failure to break the
// body sends it unbroken rather than an error, so the mock never fails by accident.
func writeReports(w http.ResponseWriter, reports any, mode string) {
	body, err := json.Marshal(reports)
	if err != nil {
		failure(w, 500, "reports could not be encoded")
		return
	}
	if broken, err := breaking.Apply(mode, body); err == nil {
		body = broken
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(body)
}
