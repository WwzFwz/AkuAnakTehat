package ingest

import (
	"context"
	app "example.com/akuanaktehat/aggregator/internal/application/ingest"
	"log/slog"
	"time"
)

// Stream is a source of ingest messages whose progress is committed after processing.
type Stream interface {
	Poll(ctx context.Context) ([]app.Message, error)
	Commit(ctx context.Context) error
}

// Handler applies messages. Every error it returns is transient.
type Handler interface {
	Handle(ctx context.Context, message app.Message) (app.Result, error)
	HandleCatalog(ctx context.Context, messages []app.Message) (app.Result, error)
	Divert(ctx context.Context, message app.Message, cause error) error
}

// Observer receives the outcome of every message, for metrics and logs.
type Observer func(message app.Message, result app.Result, elapsed time.Duration)

// Worker moves messages from the stream into storage. It never exits on a storage
// failure: it retries with backoff, and after RetryBudget it diverts the message to
// unprocessed so the rest of the stream keeps flowing.
type Worker struct {
	Stream       Stream
	Handler      Handler
	RetryBudget  time.Duration
	CatalogChunk int
	Logger       *slog.Logger
	Observe      Observer
}

func (w *Worker) Run(ctx context.Context) {
	for ctx.Err() == nil {
		messages, err := w.Stream.Poll(ctx)
		if err != nil && ctx.Err() == nil {
			w.Logger.Warn("ingest_fetch_failed", "reason", err.Error())
		}
		if ctx.Err() != nil {
			return
		}
		w.process(ctx, messages)
		if err = w.Stream.Commit(ctx); err != nil && ctx.Err() == nil {
			w.Logger.Warn("ingest_commit_failed", "reason", err.Error())
		}
	}
}

// process keeps stream order: catalog runs go in chunks, everything else one by one.
func (w *Worker) process(ctx context.Context, messages []app.Message) {
	for start := 0; start < len(messages) && ctx.Err() == nil; {
		end := w.catalogRunEnd(messages, start)
		if end > start {
			w.applyCatalog(ctx, messages[start:end])
			start = end
			continue
		}
		w.applyOne(ctx, messages[start])
		start++
	}
}

func (w *Worker) catalogRunEnd(messages []app.Message, start int) int {
	end := start
	for end < len(messages) && end-start < w.CatalogChunk && messages[end].Kind == app.KindCatalogRecord {
		end++
	}
	return end
}

func (w *Worker) applyOne(ctx context.Context, message app.Message) {
	started := time.Now()
	result, err := retry(ctx, w.RetryBudget, func() (app.Result, error) { return w.Handler.Handle(ctx, message) })
	if err != nil && ctx.Err() == nil {
		w.divert(ctx, message, err)
		result = app.Result{Unprocessed: 1}
	}
	w.Observe(message, result, time.Since(started))
}

func (w *Worker) applyCatalog(ctx context.Context, messages []app.Message) {
	started := time.Now()
	result, err := retry(ctx, w.RetryBudget, func() (app.Result, error) { return w.Handler.HandleCatalog(ctx, messages) })
	if err == nil {
		w.Observe(messages[0], result, time.Since(started))
		return
	}
	for _, message := range messages {
		w.applyOne(ctx, message)
	}
}

// divert keeps trying until some unit stores the message: committing the offset
// without it stored anywhere would lose data.
func (w *Worker) divert(ctx context.Context, message app.Message, cause error) {
	_, err := retry(ctx, 0, func() (app.Result, error) { return app.Result{}, w.Handler.Divert(ctx, message, cause) })
	if err == nil {
		w.Logger.Warn("ingest_diverted", "message_id", message.ID, "kind", message.Kind, "correlation_id", message.CorrelationID,
			"reason", cause.Error())
	}
}
