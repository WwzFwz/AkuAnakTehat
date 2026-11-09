package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"example.com/akuanaktehat/bmkg-mock/internal/observability"
	"log/slog"
	"net/http"
	"regexp"
	"time"
)

var correlationPattern = regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,128}$`)

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func failure(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
func since(r *http.Request) (time.Time, error) {
	value := r.URL.Query().Get("since")
	if value == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, value)
}
func delay(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type responseRecorder struct {
	http.ResponseWriter
	status int
}

func (r *responseRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
		r.ResponseWriter.WriteHeader(code)
	}
}
func (r *responseRecorder) Write(data []byte) (int, error) {
	if r.status == 0 {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(data)
}

// finalStatus is the status the client saw, or 499 when it left before any answer.
func (r *responseRecorder) finalStatus(ctx context.Context) int {
	if r.status != 0 {
		return r.status
	}
	if ctx.Err() != nil {
		return 499
	}
	return http.StatusOK
}

// observe gives every request a correlation ID, a span, a metric, and one log line.
// The route pattern is read after next runs, because the router sets it on r.
func observe(next http.Handler, metrics *observability.Metrics, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := correlationID(r)
		if err != nil {
			failure(w, 503, "random source unavailable")
			return
		}
		w.Header().Set("X-Correlation-ID", id)
		ctx, span := observability.StartRequestSpan(r, id)
		defer span.End()
		r = r.WithContext(ctx)
		start, recorder := time.Now(), &responseRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		status := recorder.finalStatus(ctx)
		observability.EndRequestSpan(span, r.Pattern, status)
		metrics.ObserveRequest(r.Pattern, status, time.Since(start))
		logger.Info("http_request", "correlation_id", id, "trace_id", observability.TraceID(ctx), "method", r.Method,
			"path", r.URL.Path, "status", status, "latency_ms", float64(time.Since(start).Microseconds())/1000)
	})
}

func correlationID(r *http.Request) (string, error) {
	if id := r.Header.Get("X-Correlation-ID"); correlationPattern.MatchString(id) {
		return id, nil
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
