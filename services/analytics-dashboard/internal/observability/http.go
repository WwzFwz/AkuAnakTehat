package observability

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"time"
)

type contextKey struct{}

var validID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func ID(ctx context.Context) string { v, _ := ctx.Value(contextKey{}).(string); return v }
func Logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", serviceName)
}

type response struct {
	http.ResponseWriter
	status int
}

func (w *response) WriteHeader(s int) { w.status = s; w.ResponseWriter.WriteHeader(s) }

// Middleware gives every request a correlation ID, a span, a metric, and one log line.
// The route pattern is read after next runs, because the router sets it on r.
func Middleware(log *slog.Logger, metrics *Metrics, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := correlationID(r)
		w.Header().Set("X-Correlation-ID", id)
		ctx, span := StartRequestSpan(r, id)
		defer span.End()
		r = r.WithContext(context.WithValue(ctx, contextKey{}, id))
		start := time.Now()
		rw := &response{ResponseWriter: w, status: 200}
		next.ServeHTTP(rw, r)
		EndRequestSpan(span, r.Pattern, rw.status)
		metrics.ObserveRequest(r.Pattern, rw.status, time.Since(start))
		log.Info("request", "correlation_id", id, "trace_id", TraceID(ctx), "operation", r.Method,
			"latency_ms", time.Since(start).Milliseconds(), "status", rw.status)
	})
}

func correlationID(r *http.Request) string {
	if id := r.Header.Get("X-Correlation-ID"); validID.MatchString(id) {
		return id
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
