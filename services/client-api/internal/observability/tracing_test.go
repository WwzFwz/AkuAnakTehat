package observability

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func endedSpan(pattern string, status int) sdktrace.ReadOnlySpan {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	_, span := provider.Tracer("test").Start(context.Background(), "HTTP GET")
	EndRequestSpan(span, pattern, status)
	span.End()
	return recorder.Ended()[0]
}

func TestRequestSpanIsNamedAfterTheRoutePattern(t *testing.T) {
	span := endedSpan("GET /volcanic-reports", 200)

	if span.Name() != "HTTP GET /volcanic-reports" || span.Status().Code == codes.Error {
		t.Fatalf("name %q status %v", span.Name(), span.Status())
	}
}

func TestRequestSpanOfUnknownPathIsNamedUnmatched(t *testing.T) {
	span := endedSpan("", 404)

	if span.Name() != "HTTP unmatched" {
		t.Fatalf("name %q", span.Name())
	}
}

func TestRequestSpanMarksServerErrors(t *testing.T) {
	span := endedSpan("GET /volcanic-reports", 503)

	if span.Status().Code != codes.Error {
		t.Fatalf("status %v", span.Status())
	}
}
