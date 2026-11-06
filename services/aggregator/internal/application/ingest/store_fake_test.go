package ingest

import (
	"context"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/domain/tsunami"
	"maps"
	"sort"
	"strings"
	"time"
)

// memState is everything a unit holds. Transactions work on a copy and swap it in on commit.
type memState struct {
	hazards     map[string]StoredHazard
	warnings    map[string]StoredWarning
	held        map[string]string
	unprocessed map[string]Unprocessed
	outbox      []OutboxEvent
}

func (m memState) clone() memState {
	return memState{hazards: maps.Clone(m.hazards), warnings: maps.Clone(m.warnings), held: maps.Clone(m.held),
		unprocessed: maps.Clone(m.unprocessed), outbox: append([]OutboxEvent(nil), m.outbox...)}
}

type memStore struct {
	state     memState
	positions map[string]time.Time
	polls     []PollStatus
	reports   map[string]FieldReport
	failTx    error
	clock     time.Time
}

func newMemStore() *memStore {
	return &memStore{
		state:     memState{hazards: map[string]StoredHazard{}, warnings: map[string]StoredWarning{}, held: map[string]string{}, unprocessed: map[string]Unprocessed{}},
		positions: map[string]time.Time{}, reports: map[string]FieldReport{},
		clock: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC),
	}
}

func (m *memStore) WithHazardTx(_ context.Context, _ string, fn func(Tx) error) error {
	if m.failTx != nil {
		return m.failTx
	}
	tx := &memTx{state: m.state.clone(), now: m.clock}
	if err := fn(tx); err != nil {
		return err
	}
	m.state = tx.state
	m.clock = m.clock.Add(time.Second)
	return nil
}

func (m *memStore) GroupByUnit(ids []string) [][]int {
	if len(ids) == 0 {
		return nil
	}
	group := make([]int, len(ids))
	for i := range ids {
		group[i] = i
	}
	return [][]int{group}
}

func (m *memStore) SaveUnprocessed(ctx context.Context, row Unprocessed) error {
	return m.WithHazardTx(ctx, row.HazardID, func(tx Tx) error { return tx.SaveUnprocessed(ctx, row) })
}

func (m *memStore) SavePollPosition(_ context.Context, endpoint string, at time.Time) error {
	if at.After(m.positions[endpoint]) {
		m.positions[endpoint] = at
	}
	return nil
}

func (m *memStore) RecordPoll(_ context.Context, status PollStatus) error {
	m.polls = append(m.polls, status)
	return nil
}

func (m *memStore) RecordSourceStatus(context.Context, SourceStatus) error { return nil }

func (m *memStore) SaveFieldReport(_ context.Context, report FieldReport) (FieldReportOutcome, error) {
	old, found := m.reports[report.ReportID]
	switch {
	case !found:
		m.reports[report.ReportID] = report
		return ReportStored, nil
	case old.ContentSHA256 == report.ContentSHA256:
		return ReportDuplicate, nil
	}
	return ReportConflict, nil
}

type memTx struct {
	state memState
	now   time.Time
}

func (t *memTx) Now(context.Context) (time.Time, error) { return t.now, nil }

func (t *memTx) FindHazard(_ context.Context, id string) (StoredHazard, bool, error) {
	stored, ok := t.state.hazards[id]
	return stored, ok, nil
}

func (t *memTx) PutHazard(_ context.Context, stored StoredHazard) error {
	t.state.hazards[stored.Record.Event.ID] = stored
	return nil
}

func (t *memTx) FindWarning(_ context.Context, id string) (StoredWarning, bool, error) {
	stored, ok := t.state.warnings[id]
	return stored, ok, nil
}

func (t *memTx) PutWarning(_ context.Context, stored StoredWarning) error {
	t.state.warnings[stored.Warning.ID] = stored
	return nil
}

func (t *memTx) WarningsFor(_ context.Context, related string) ([]tsunami.Warning, error) {
	var out []tsunami.Warning
	for _, stored := range t.state.warnings {
		if stored.Warning.RelatedID == related {
			out = append(out, stored.Warning)
		}
	}
	return out, nil
}

// AppendOutbox enforces the foreign key of the real schema.
func (t *memTx) AppendOutbox(_ context.Context, event OutboxEvent) error {
	if _, ok := t.state.hazards[event.HazardID]; !ok {
		return errors.New("outbox row references a missing hazard")
	}
	t.state.outbox = append(t.state.outbox, event)
	return nil
}

func (t *memTx) HeldBy(_ context.Context, id string) (string, bool, error) {
	blocker, ok := t.state.held[id]
	return blocker, ok, nil
}

func (t *memTx) Hold(_ context.Context, id, messageID string) error {
	t.state.held[id] = messageID
	return nil
}

func (t *memTx) Release(_ context.Context, id, resolvedID string) error {
	delete(t.state.held, id)
	if row, ok := t.state.unprocessed[resolvedID]; ok {
		row.Status = StatusRecovered
		t.state.unprocessed[resolvedID] = row
	}
	next := t.oldestHeldRow(id)
	if next == "" {
		return nil
	}
	t.state.held[id] = next
	row := t.state.unprocessed[next]
	due := t.now
	row.NextAttemptAt = &due
	t.state.unprocessed[next] = row
	return nil
}

func (t *memTx) oldestHeldRow(id string) string {
	var candidates []Unprocessed
	for _, row := range t.state.unprocessed {
		if row.HazardID == id && row.Status == StatusRetrying && strings.HasPrefix(row.Reason, ErrHeldBehind.Error()) {
			candidates = append(candidates, row)
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].ReceivedAt.Before(candidates[j].ReceivedAt) })
	if len(candidates) == 0 {
		return ""
	}
	return candidates[0].MessageID
}

func (t *memTx) SaveUnprocessed(_ context.Context, row Unprocessed) error {
	if row.MessageID == "" {
		return errors.New("unprocessed row without id")
	}
	t.state.unprocessed[row.MessageID] = row
	return nil
}

// markRecovered mimics the unprocessed adapter after a successful reprocess.
func (m *memStore) markRecovered(id string) {
	row := m.state.unprocessed[id]
	row.Status = StatusRecovered
	m.state.unprocessed[id] = row
}

func (m *memStore) openRows() []string {
	var ids []string
	for id, row := range m.state.unprocessed {
		if row.Status != StatusRecovered {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func (t *memTx) OpenRowFor(_ context.Context, hazardID, sha string) (string, bool, error) {
	for id, row := range t.state.unprocessed {
		if row.HazardID == hazardID && row.Truncation.SHA256 == sha && row.Status != StatusRecovered {
			return id, true, nil
		}
	}
	return "", false, nil
}
