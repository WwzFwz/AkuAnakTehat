package contract

// Position is where a record sits in Kafka. The view stores the next position in
// the same transaction as the change the record caused.
type Position struct {
	Topic     string
	Partition int32
	Offset    int64
}
