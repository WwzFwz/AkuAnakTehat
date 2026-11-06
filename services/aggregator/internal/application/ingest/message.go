package ingest

import "time"

// Message kinds, as listed in docs/api/topics.md.
const (
	KindPollResponse      = "poll_response"
	KindPollStatus        = "poll_status"
	KindSourceStatus      = "source_status"
	KindCanonicalHazard   = "canonical_hazard"
	KindContractViolation = "contract_violation"
	KindCatalogRecord     = "catalog_record"
	KindFieldReport       = "field_report"
)

// SourceFieldReport is the message source of Tim Lapangan reports. It is not a HazardEvent source.
const SourceFieldReport = "FIELD_REPORT"

// Position identifies where a message sits in its stream. Offsets only compare within one stream.
type Position struct {
	Stream string
	Offset int64
}

// Before reports whether p was written earlier than other in the same stream.
func (p Position) Before(other Position) bool {
	return p.Stream != "" && p.Stream == other.Stream && p.Offset < other.Offset
}

// Message is one record read from an ingest topic, with its headers already parsed.
type Message struct {
	ID              string
	Kind            string
	Source          string
	Endpoint        string
	CorrelationID   string
	ReceivedAt      time.Time
	PollPosition    time.Time
	ViolationReason string
	TraceParent     string
	Payload         []byte
	Truncation      Truncation
	Position        Position
}

// Truncation describes a payload the poller could only forward in part.
type Truncation struct {
	Truncated bool
	Size      int64
	SHA256    string
}

// Result counts what happened to the records of one message. Unresolved names the
// unprocessed rows this call wrote, so a reprocess can tell whether its row recovered.
type Result struct {
	Stored, Unchanged, Stale, Unprocessed, Held int
	Unresolved                                  []string
	UnknownFields                               []string
}

func (r *Result) add(other Result) {
	r.Stored += other.Stored
	r.Unchanged += other.Unchanged
	r.Stale += other.Stale
	r.Unprocessed += other.Unprocessed
	r.Held += other.Held
	r.Unresolved = append(r.Unresolved, other.Unresolved...)
	r.UnknownFields = mergeNames(r.UnknownFields, other.UnknownFields)
}

// mergeNames adds names that are not in list yet, keeping first-seen order.
func mergeNames(list, names []string) []string {
	for _, name := range names {
		if !contains(list, name) {
			list = append(list, name)
		}
	}
	return list
}

func contains(list []string, name string) bool {
	for _, item := range list {
		if item == name {
			return true
		}
	}
	return false
}

// Resolves reports whether the call left no unprocessed row named messageID.
func (r Result) Resolves(messageID string) bool {
	for _, id := range r.Unresolved {
		if id == messageID {
			return false
		}
	}
	return true
}
