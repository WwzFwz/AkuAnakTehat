package observability

import (
	"context"
	"net/http"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "example.com/akuanaktehat/client-api"

var propagator = propagation.TraceContext{}

// StartTracing exports spans over OTLP HTTP when OTEL_EXPORTER_OTLP_ENDPOINT is set.
// The exporter drops spans when the collector is down, so tracing never blocks a request.
// Sampling follows OTEL_TRACES_SAMPLER and OTEL_TRACES_SAMPLER_ARG, read by the SDK itself.
func StartTracing(ctx context.Context) (func(context.Context) error, error) {
	otel.SetTextMapPropagator(propagator)
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" {
		return func(context.Context) error { return nil }, nil
	}
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, err
	}
	res := resource.NewSchemaless(attribute.String("service.name", serviceName))
	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter), sdktrace.WithResource(res))
	otel.SetTracerProvider(provider)
	return provider.Shutdown, nil
}

// StartRequestSpan continues the caller's trace, so a request from Tim Lapangan, Media, or Ops
// starts the trace that follows it into the Aggregator. The name is set by EndRequestSpan,
// once the router has matched the route.
func StartRequestSpan(r *http.Request, correlationID string) (context.Context, trace.Span) {
	ctx := propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
	return otel.Tracer(tracerName).Start(ctx, "HTTP "+r.Method, trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(attribute.String("bnpb.correlation_id", correlationID)))
}

// EndRequestSpan names the span after the route pattern and marks server errors.
func EndRequestSpan(span trace.Span, pattern string, status int) {
	method, route := splitPattern(pattern)
	name := "HTTP " + route
	if method != "" {
		name = "HTTP " + method + " " + route
	}
	span.SetName(name)
	span.SetAttributes(attribute.Int("http.response.status_code", status))
	if status >= http.StatusInternalServerError {
		span.SetStatus(codes.Error, http.StatusText(status))
	}
}

// StartProduceSpan opens the kafka.produce span of docs/api/metrics.md for one record.
func StartProduceSpan(ctx context.Context, topic, correlationID string) (context.Context, trace.Span) {
	return otel.Tracer(tracerName).Start(ctx, "kafka.produce "+topic, trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(attribute.String("bnpb.correlation_id", correlationID)))
}

// EndSpan marks the span failed when err is set, then ends it.
func EndSpan(span trace.Span, err error) {
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}

// TraceParent is the W3C traceparent of ctx for a Kafka header, or "" without a trace.
func TraceParent(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	propagator.Inject(ctx, carrier)
	return carrier.Get("traceparent")
}

// TraceID is the hex trace ID of ctx, for log lines.
func TraceID(ctx context.Context) string {
	spanContext := trace.SpanContextFromContext(ctx)
	if !spanContext.HasTraceID() {
		return ""
	}
	return spanContext.TraceID().String()
}
