package observability

import (
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// Transport wraps the HTTP client of a dependency. Every call gets a client span,
// carries traceparent and the request's correlation ID so the dependency joins the
// same trace and logs, and is counted in the outbound metrics.
type Transport struct {
	Base       http.RoundTripper
	Metrics    *Metrics
	Dependency string
}

func (t Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	id := ID(r.Context())
	ctx, span := otel.Tracer(tracerName).Start(r.Context(), r.Method+" "+t.Dependency,
		trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(attribute.String("bnpb.correlation_id", id)))
	defer span.End()
	r = r.Clone(ctx)
	propagator.Inject(ctx, propagation.HeaderCarrier(r.Header))
	if id != "" {
		r.Header.Set("X-Correlation-ID", id)
	}
	start := time.Now()
	resp, err := t.Base.RoundTrip(r)
	failed := err != nil || resp.StatusCode >= http.StatusInternalServerError
	if failed {
		span.SetStatus(codes.Error, "dependency call failed")
	}
	t.Metrics.ObserveOutbound(OutboundCall{Dependency: t.Dependency, Operation: operationOf(r.URL.Path),
		Elapsed: time.Since(start), Failed: failed})
	return resp, err
}

// operationOf names the route family, a small fixed set, never the raw path.
func operationOf(path string) string {
	if strings.HasPrefix(path, "/internal/analytics") {
		return "analytics"
	}
	return "other"
}
