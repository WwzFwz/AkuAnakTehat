package observability

import (
	"context"
	"net/http"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "example.com/akuanaktehat/sensor-adapter"

var propagator = propagation.TraceContext{}

// StartTracing exports spans over OTLP HTTP when OTEL_EXPORTER_OTLP_ENDPOINT is set.
// The batch exporter drops spans when the collector is down, so tracing never blocks.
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

// StartSpan opens a span named per docs/api/metrics.md.
func StartSpan(ctx context.Context, name string, attributes ...attribute.KeyValue) (context.Context, trace.Span) {
	return otel.Tracer(tracerName).Start(ctx, name, trace.WithAttributes(attributes...))
}

// TraceParent returns the W3C traceparent of ctx, or an empty string.
func TraceParent(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	propagator.Inject(ctx, carrier)
	return carrier.Get("traceparent")
}

// InjectHTTP writes the current trace context into outgoing HTTP headers.
func InjectHTTP(ctx context.Context, header http.Header) {
	propagator.Inject(ctx, propagation.HeaderCarrier(header))
}

// Tracer implements poller.Tracer with OpenTelemetry.
type Tracer struct{}

// Start opens a span with the sensor source attribute.
func (Tracer) Start(ctx context.Context, name string) (context.Context, func()) {
	ctx, span := StartSpan(ctx, name, attribute.String("bnpb.source", "SENSOR_PANTAI"))
	return ctx, func() { span.End() }
}
