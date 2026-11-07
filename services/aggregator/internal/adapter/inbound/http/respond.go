package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"example.com/akuanaktehat/aggregator/internal/observability"
	"go.opentelemetry.io/otel/attribute"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type correlationKey struct{}

// errorBody is the M1 error shape of every route except the Audit API.
type errorBody struct {
	status  int
	code    string
	message string
}

type errorResponse struct {
	Error         string `json:"error"`
	Message       string `json:"message"`
	CorrelationID string `json:"correlation_id"`
}

func writeMappedError(w http.ResponseWriter, r *http.Request, err error) {
	body := classifyError(err)
	if body.status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "2")
	}
	writeError(w, r, body)
}

func writeError(w http.ResponseWriter, r *http.Request, body errorBody) {
	writeJSON(w, body.status, errorResponse{Error: body.code, Message: body.message, CorrelationID: correlationID(r)})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// withKey admits requests whose X-Internal-Key matches the credential of this route.
func (h *handler) withKey(expected string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !validInternalKey(expected, r.Header.Get("X-Internal-Key")) {
			writeError(w, r, errorBody{http.StatusUnauthorized, "invalid_credentials", "internal credential is invalid"})
			return
		}
		next(w, r)
	}
}

// instrument records the request metric and span under the route pattern, never the raw path.
func (h *handler) instrument(pattern string, next http.HandlerFunc) http.Handler {
	method, route, _ := strings.Cut(pattern, " ")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		ctx, span := observability.StartSpan(r.Context(), "HTTP "+pattern, attribute.String("bnpb.correlation_id", correlationID(r)))
		defer span.End()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next(recorder, r.WithContext(ctx))
		if h.config.Metrics != nil {
			h.config.Metrics.HTTPRequests.WithLabelValues(route, method, strconv.Itoa(recorder.status)).Inc()
			h.config.Metrics.HTTPDuration.WithLabelValues(route, method).Observe(time.Since(started).Seconds())
		}
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

func withCorrelation(w http.ResponseWriter, r *http.Request) (*http.Request, string) {
	id := r.Header.Get("X-Correlation-ID")
	if !validCorrelationID(id) {
		id = newCorrelationID()
	}
	r.Header.Set("X-Correlation-ID", id)
	w.Header().Set("X-Correlation-ID", id)
	return r, id
}

func correlationID(r *http.Request) string {
	if id, ok := r.Context().Value(correlationKey{}).(string); ok && id != "" {
		return id
	}
	return r.Header.Get("X-Correlation-ID")
}

func validCorrelationID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func newCorrelationID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err == nil {
		return hex.EncodeToString(b)
	}
	return "aggregator-" + time.Now().UTC().Format("20060102150405.000000000")
}
