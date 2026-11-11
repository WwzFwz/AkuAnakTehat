package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"example.com/akuanaktehat/analytics-dashboard/internal/aggregator"
	"example.com/akuanaktehat/analytics-dashboard/internal/observability"
	"example.com/akuanaktehat/analytics-dashboard/internal/view"
	"example.com/akuanaktehat/analytics-dashboard/web"
)

type SummaryReader interface {
	Summary(ctx context.Context, period aggregator.Period) (aggregator.Summary, error)
}

type rangeChoice struct {
	span   time.Duration
	bucket string
}

// ranges are the choices on the page. A zero span means no lower bound, which is the
// only choice whose totals can be compared with a full count through the Audit API.
var ranges = map[string]rangeChoice{
	"24h":  {24 * time.Hour, aggregator.BucketHour},
	"7d":   {7 * 24 * time.Hour, aggregator.BucketDay},
	"30d":  {30 * 24 * time.Hour, aggregator.BucketDay},
	"365d": {365 * 24 * time.Hour, aggregator.BucketDay},
	"all":  {0, aggregator.BucketDay},
}

const defaultRange = "7d"

var errUnknownRange = errors.New("invalid_range")

type handler struct {
	reader SummaryReader
	now    func() time.Time
	logger *slog.Logger
}

func New(reader SummaryReader, now func() time.Time, logger *slog.Logger) http.Handler {
	h := handler{reader: reader, now: now, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/summary", h.summary)
	mux.Handle("GET /", http.FileServerFS(web.Files))
	return mux
}

func (h handler) summary(w http.ResponseWriter, r *http.Request) {
	period, err := parsePeriod(r.URL.Query().Get("range"), h.now())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_range")
		return
	}
	summary, err := h.reader.Summary(r.Context(), period)
	if errors.Is(err, aggregator.ErrInvalidPeriod) {
		writeError(w, http.StatusBadRequest, "range_too_long")
		return
	}
	if err != nil {
		h.logger.Warn("summary_unavailable", "error", err, "correlation_id", observability.ID(r.Context()))
		writeError(w, http.StatusServiceUnavailable, "dependency_unavailable")
		return
	}
	writeJSON(w, http.StatusOK, view.Build(summary))
}

// parsePeriod turns a range choice into the period asked of the Aggregator. No upper
// bound is set, so events that arrive while the page is open are still counted.
func parsePeriod(name string, now time.Time) (aggregator.Period, error) {
	if name == "" {
		name = defaultRange
	}
	choice, ok := ranges[name]
	if !ok {
		return aggregator.Period{}, errUnknownRange
	}
	period := aggregator.Period{Bucket: choice.bucket}
	if choice.span > 0 {
		from := now.UTC().Add(-choice.span)
		period.From = &from
	}
	return period, nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}
