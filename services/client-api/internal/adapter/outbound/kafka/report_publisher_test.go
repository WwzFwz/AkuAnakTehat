package kafka

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/akuanaktehat/client-api/internal/application"
	"example.com/akuanaktehat/client-api/internal/observability"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/trace"
)

const reportID = "0199b1c2-8f00-7000-8000-00000000f001"

type publisherFixture struct {
	cluster   *kfake.Cluster
	publisher *ReportPublisher
	metrics   *observability.Metrics
}

func newPublisherFixture(t *testing.T) publisherFixture {
	t.Helper()
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, topic))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)
	metrics := observability.NewMetrics()
	publisher, err := NewReportPublisher(cluster.ListenAddrs(), metrics)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(publisher.Close)
	return publisherFixture{cluster: cluster, publisher: publisher, metrics: metrics}
}

func (f publisherFixture) publish(t *testing.T, ctx context.Context) {
	t.Helper()
	report := application.FieldReport{ReportID: reportID, ReceivedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
	if err := f.publisher.Publish(ctx, report, "corr-1"); err != nil {
		t.Fatal(err)
	}
}

func (f publisherFixture) readBack(t *testing.T) *kgo.Record {
	t.Helper()
	reader, err := kgo.NewClient(kgo.SeedBrokers(f.cluster.ListenAddrs()...), kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	records := reader.PollFetches(ctx).Records()
	if len(records) != 1 {
		t.Fatalf("records %d", len(records))
	}
	return records[0]
}

func header(record *kgo.Record, key string) string {
	for _, h := range record.Headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}

func tracedContext() context.Context {
	traceID, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	spanID, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	parent := trace.SpanContextConfig{TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled}
	return trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(parent))
}

func TestReportIsKeyedByItsID(t *testing.T) {
	f := newPublisherFixture(t)

	f.publish(t, context.Background())

	if record := f.readBack(t); string(record.Key) != reportID || header(record, "message_id") != reportID {
		t.Fatalf("key %q headers %v", record.Key, record.Headers)
	}
}

func TestReportCarriesTheTraceOfTheRequest(t *testing.T) {
	f := newPublisherFixture(t)

	f.publish(t, tracedContext())

	if got := header(f.readBack(t), "traceparent"); !strings.Contains(got, "4bf92f3577b34da6a3ce929d0e0e4736") {
		t.Fatalf("traceparent %q", got)
	}
}

func TestReportWithoutTraceHasNoTraceHeader(t *testing.T) {
	f := newPublisherFixture(t)

	f.publish(t, context.Background())

	if got := header(f.readBack(t), "traceparent"); got != "" {
		t.Fatalf("traceparent %q", got)
	}
}

func TestPublishedReportIsCounted(t *testing.T) {
	f := newPublisherFixture(t)

	f.publish(t, context.Background())

	recorder := httptest.NewRecorder()
	f.metrics.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	want := `bnpb_kafka_records_produced_total{outcome="ok",service="client-api",topic="bnpb.field-reports.v1"} 1`
	if !strings.Contains(recorder.Body.String(), want) {
		t.Fatalf("missing %s in\n%s", want, recorder.Body.String())
	}
}
