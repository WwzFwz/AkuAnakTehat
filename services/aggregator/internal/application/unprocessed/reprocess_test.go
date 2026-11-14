package unprocessed

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/application/ingest"
	"testing"
	"time"
)

// passStore records the pass start it receives and hands out the rows it holds.
type passStore struct {
	Store
	rows          []Row
	untriedLeft   int
	claimedSince  time.Time
	countedSince  time.Time
	claimedLimits []int
	touched       []string
}

func (p *passStore) ClaimForReprocess(_ context.Context, _ string, limit int, passStart time.Time) ([]Row, []string) {
	p.claimedSince, p.claimedLimits = passStart, append(p.claimedLimits, limit)
	return p.rows, []string{}
}

func (p *passStore) CountOpen(_ context.Context, _ string, passStart time.Time) (int, error) {
	p.countedSince = passStart
	return p.untriedLeft, nil
}

func (p *passStore) MarkRecovered(context.Context, Row) error { return nil }

func (p *passStore) Touch(_ context.Context, row Row) error {
	p.touched = append(p.touched, row.MessageID)
	return nil
}

// stillBroken leaves every message unresolved, like a change nobody declared.
type stillBroken struct{}

func (stillBroken) Reprocess(_ context.Context, row ingest.Unprocessed) (ingest.Result, error) {
	return ingest.Result{Unresolved: []string{row.MessageID}}, nil
}

func TestRemainingCountsOnlyRowsNotTriedInThisPass(t *testing.T) {
	passStart := time.Date(2026, 11, 14, 5, 0, 0, 0, time.UTC)
	store := &passStore{rows: []Row{{Unprocessed: ingest.Unprocessed{MessageID: "a"}}, {Unprocessed: ingest.Unprocessed{MessageID: "b"}}}, untriedLeft: 3}

	report, err := Service{Store: store, Reprocessor: stillBroken{}, PassStart: passStart}.Reprocess(context.Background(), "PVMBG", 2)

	if err != nil || report.StillUnprocessed != 2 || report.Remaining != 3 {
		t.Fatalf("err %v report %+v; want 2 still unprocessed and 3 remaining", err, report)
	}
	if !store.claimedSince.Equal(passStart) || !store.countedSince.Equal(passStart) {
		t.Fatalf("pass start not passed to the store: claimed %v counted %v", store.claimedSince, store.countedSince)
	}
	if len(store.touched) != 2 {
		t.Fatalf("touched %v; every unresolved row must record its try so the pass moves on", store.touched)
	}
}
