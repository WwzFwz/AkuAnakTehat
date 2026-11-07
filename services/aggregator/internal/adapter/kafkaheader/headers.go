// Package kafkaheader holds the Kafka header names of docs/api/topics.md, shared by
// the Kafka writers and readers of the Aggregator.
package kafkaheader

import (
	"github.com/twmb/franz-go/pkg/kgo"
	"regexp"
	"time"
)

const (
	MessageID       = "message_id"
	Kind            = "kind"
	Source          = "source"
	ReceivedAt      = "received_at"
	CorrelationID   = "correlation_id"
	TraceParent     = "traceparent"
	Endpoint        = "endpoint"
	PollPosition    = "poll_position"
	ContentType     = "content_type"
	PayloadSize     = "payload_size"
	PayloadSHA256   = "payload_sha256"
	ViolationReason = "violation_reason"
)

// Topic names of docs/api/topics.md that the Aggregator reads or writes.
const (
	TopicPollControl  = "bnpb.poll.control.v1"
	TopicIngestRaw    = "bnpb.ingest.raw.v1"
	TopicCatalogRaw   = "bnpb.catalog.raw.v1"
	TopicFieldReports = "bnpb.field-reports.v1"
	TopicHazardEvents = "bnpb.hazard-events.v1"
)

// MaxRecordBytes is the topic limit; producers and fetchers use the same value.
const MaxRecordBytes = 16 << 20

var messageIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// ValidMessageID reports whether id follows the message_id rule.
func ValidMessageID(id string) bool { return messageIDPattern.MatchString(id) }

// Stamp formats a time as the headers expect.
func Stamp(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

// Builder collects headers in a fixed order.
type Builder []kgo.RecordHeader

// Add appends a header when value is not empty.
func (b Builder) Add(key, value string) Builder {
	if value == "" {
		return b
	}
	return append(b, kgo.RecordHeader{Key: key, Value: []byte(value)})
}

// Lookup returns the first value of key in headers.
func Lookup(headers []kgo.RecordHeader, key string) string {
	for _, header := range headers {
		if header.Key == key {
			return string(header.Value)
		}
	}
	return ""
}
