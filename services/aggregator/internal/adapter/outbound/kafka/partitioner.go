package kafka

import (
	"example.com/akuanaktehat/aggregator/internal/adapter/kafkaheader"
	"github.com/twmb/franz-go/pkg/kgo"
)

// controlAwarePartitioner sends control records to the partition the writer chose,
// because partition 0 belongs to BMKG and 1 to PVMBG, and hashes every other key
// like the Java client so keys keep their partition across producers.
func controlAwarePartitioner() kgo.Partitioner {
	return partitioner{manual: kgo.ManualPartitioner(), hashed: kgo.StickyKeyPartitioner(nil)}
}

type partitioner struct {
	manual kgo.Partitioner
	hashed kgo.Partitioner
}

func (p partitioner) ForTopic(topic string) kgo.TopicPartitioner {
	if topic == kafkaheader.TopicPollControl {
		return p.manual.ForTopic(topic)
	}
	return p.hashed.ForTopic(topic)
}
