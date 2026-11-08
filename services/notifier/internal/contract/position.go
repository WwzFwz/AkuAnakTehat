package contract

// Position is where a record sits in Kafka. Notifier stores the next position in
// the same transaction as the processed marker of that record.
type Position struct {
	Topic     string
	Partition int32
	Offset    int64
}
