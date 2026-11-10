package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/akuanaktehat/analytics-dashboard/internal/aggregator"
)

var fixedNow = time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)

// recordingReader answers with summary or err and remembers the period it was asked for.
type recordingReader struct {
	summary aggregator.Summary
	err     error
	period  *aggregator.Period
}

func (r *recordingReader) Summary(_ context.Context, period aggregator.Period) (aggregator.Summary, error) {
	r.period = &period
	return r.summary, r.err
}

func newReader() *recordingReader {
	return &recordingReader{summary: aggregator.Summary{Bucket: "day", Total: 5,
		Totals: map[string]int{"SEISMIC": 4, "TSUNAMI": 1, "VOLCANIC": 1}}}
}

func serve(reader *recordingReader, path string) *httptest.ResponseRecorder {
	handler := New(reader, func() time.Time { return fixedNow }, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func TestDefaultRangeIsTheLastSevenDays(t *testing.T) {
	reader := newReader()

	serve(reader, "/api/summary")

	want := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	if reader.period.From == nil || !reader.period.From.Equal(want) || reader.period.Bucket != "day" {
		t.Fatalf("period %+v", reader.period)
	}
}

func TestLastDayIsCountedPerHour(t *testing.T) {
	reader := newReader()

	serve(reader, "/api/summary?range=24h")

	want := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	if !reader.period.From.Equal(want) || reader.period.Bucket != "hour" {
		t.Fatalf("period %+v", reader.period)
	}
}

func TestAllTimeHasNoBounds(t *testing.T) {
	reader := newReader()

	serve(reader, "/api/summary?range=all")

	if reader.period.From != nil || reader.period.To != nil {
		t.Fatalf("period %+v", reader.period)
	}
}

func TestUnknownRangeIsRejectedBeforeTheAggregator(t *testing.T) {
	reader := newReader()

	recorder := serve(reader, "/api/summary?range=10y")

	if recorder.Code != http.StatusBadRequest || reader.period != nil {
		t.Fatalf("status %d period %+v", recorder.Code, reader.period)
	}
}

func TestSummaryAnswersThePageView(t *testing.T) {
	reader := newReader()

	recorder := serve(reader, "/api/summary")

	var page struct {
		Total int `json:"total"`
		Cards []struct {
			HazardType string `json:"hazard_type"`
		} `json:"cards"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil || page.Total != 5 || len(page.Cards) != 5 {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
}

func TestSummaryIsNeverCached(t *testing.T) {
	recorder := serve(newReader(), "/api/summary")

	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("headers %v", recorder.Header())
	}
}

func TestRangeTooLongForTheBucketIsExplained(t *testing.T) {
	reader := newReader()
	reader.err = aggregator.ErrInvalidPeriod

	recorder := serve(reader, "/api/summary?range=all")

	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"range_too_long"`) {
		t.Fatalf("status %d body %s", recorder.Code, recorder.Body.String())
	}
}

func TestUnavailableAggregatorGives503(t *testing.T) {
	reader := newReader()
	reader.err = aggregator.ErrUnavailable

	recorder := serve(reader, "/api/summary")

	body := recorder.Body.String()
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(body, `"dependency_unavailable"`) {
		t.Fatalf("status %d body %s", recorder.Code, body)
	}
}

func TestPageIsServedFromTheBinary(t *testing.T) {
	recorder := serve(newReader(), "/")

	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "Analitik Bencana BNPB") {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestScriptIsServedFromTheBinary(t *testing.T) {
	recorder := serve(newReader(), "/app.js")

	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "api/summary") {
		t.Fatalf("status %d", recorder.Code)
	}
}

func TestPageLoadsNothingFromOutside(t *testing.T) {
	recorder := serve(newReader(), "/")

	if body := recorder.Body.String(); strings.Contains(body, "http://") || strings.Contains(body, "https://") {
		t.Fatal("page refers to an outside address")
	}
}
