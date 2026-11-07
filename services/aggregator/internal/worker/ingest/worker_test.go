package ingest

import (
	"context"
	"errors"
	app "example.com/akuanaktehat/aggregator/internal/application/ingest"
	"io"
	"log/slog"
	"testing"
	"time"
)

type scriptedStream struct {
	batches   [][]app.Message
	commits   int
	cancelled context.CancelFunc
}

func (s *scriptedStream) Poll(context.Context) ([]app.Message, error) {
	if len(s.batches) == 0 {
		s.cancelled()
		return nil, nil
	}
	batch := s.batches[0]
	s.batches = s.batches[1:]
	return batch, nil
}

func (s *scriptedStream) Commit(context.Context) error {
	s.commits++
	return nil
}

type flakyHandler struct {
	failing  map[string]bool
	handled  []string
	diverted []string
	catalogs int
}

func (h *flakyHandler) Handle(_ context.Context, m app.Message) (app.Result, error) {
	if h.failing[m.ID] {
		return app.Result{}, errors.New("shard down")
	}
	h.handled = append(h.handled, m.ID)
	return app.Result{Stored: 1}, nil
}

func (h *flakyHandler) HandleCatalog(_ context.Context, ms []app.Message) (app.Result, error) {
	h.catalogs++
	return app.Result{Stored: len(ms)}, nil
}

func (h *flakyHandler) Divert(_ context.Context, m app.Message, _ error) error {
	h.diverted = append(h.diverted, m.ID)
	return nil
}

func TestWorkerDivertsAfterBudgetAndKeepsGoing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream := &scriptedStream{batches: [][]app.Message{{{ID: "a"}, {ID: "b"}, {ID: "c"}}}, cancelled: cancel}
	handler := &flakyHandler{failing: map[string]bool{"b": true}}
	worker := &Worker{Stream: stream, Handler: handler, RetryBudget: 30 * time.Millisecond, CatalogChunk: 10,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Observe: func(app.Message, app.Result, time.Duration) {}}

	worker.Run(ctx)

	if len(handler.handled) != 2 || len(handler.diverted) != 1 || handler.diverted[0] != "b" || stream.commits != 1 {
		t.Fatalf("handled %v diverted %v commits %d", handler.handled, handler.diverted, stream.commits)
	}
}

func TestWorkerGroupsConsecutiveCatalogRecords(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	catalog := app.Message{Kind: app.KindCatalogRecord}
	stream := &scriptedStream{batches: [][]app.Message{{catalog, catalog, catalog, {ID: "live"}, catalog}}, cancelled: cancel}
	handler := &flakyHandler{}
	worker := &Worker{Stream: stream, Handler: handler, RetryBudget: time.Second, CatalogChunk: 2,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Observe: func(app.Message, app.Result, time.Duration) {}}

	worker.Run(ctx)

	if handler.catalogs != 3 || len(handler.handled) != 1 {
		t.Fatalf("catalog calls %d handled %v", handler.catalogs, handler.handled)
	}
}
