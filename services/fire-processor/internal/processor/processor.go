// Package processor runs the fire engine over the raw satellite topic. It applies
// records in offset order and stores each batch together with its offset.
package processor

import (
	"context"
	"errors"
	"time"

	"example.com/akuanaktehat/fire-processor/internal/feedevent"
	"example.com/akuanaktehat/fire-processor/internal/fire"
)

// Record is one raw feed event read from Kafka.
type Record struct {
	KafkaOffset int64
	FeedOffset  int64
	Kind        string
	Value       []byte
	Trigger     fire.Trigger
}

// Fetched is one poll. HighWatermark is the partition end, for the lag gauge.
type Fetched struct {
	Records       []Record
	HighWatermark int64
}

// Position is where processing resumes after a restart.
type Position struct {
	KafkaOffset int64
	FeedOffset  int64
}

// Batch is stored atomically: state changes, outbox rows, and the new position.
type Batch struct {
	Changes  fire.Changes
	Position Position
}

// Fetcher reads raw records starting at the restored position.
type Fetcher interface {
	Fetch(ctx context.Context) (Fetched, error)
}

// Saver stores a batch in one transaction.
type Saver interface {
	Save(ctx context.Context, batch Batch) error
}

// Recorder receives progress numbers.
type Recorder interface {
	Applied(batch Batch, lagRecords int64, last time.Time)
	Invalid()
}

// Processor is the single writer of the fire state.
type Processor struct {
	Engine   *fire.Engine
	Fetcher  Fetcher
	Saver    Saver
	Wake     func()
	Recorder Recorder
	Position Position
}

// Run processes until ctx ends or storage fails. A storage failure stops the process,
// because the in-memory state may then be ahead of what was stored; the restart
// rebuilds memory from the last committed batch.
func (p *Processor) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		fetched, err := p.Fetcher.Fetch(ctx)
		if err != nil {
			return err
		}
		if err = p.process(ctx, fetched); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (p *Processor) process(ctx context.Context, fetched Fetched) error {
	if len(fetched.Records) == 0 {
		return nil
	}
	for _, record := range fetched.Records {
		if err := p.apply(record); err != nil {
			return err
		}
	}
	changes, err := p.Engine.Drain()
	if err != nil {
		return err
	}
	batch := Batch{Changes: changes, Position: p.Position}
	if err = p.Saver.Save(ctx, batch); err != nil {
		return err
	}
	p.Wake()
	last := fetched.Records[len(fetched.Records)-1]
	p.Recorder.Applied(batch, fetched.HighWatermark-p.Position.KafkaOffset, last.Trigger.ReceivedAt)
	return nil
}

// apply skips a feed offset that was already applied, so a duplicated raw record
// cannot change the result.
func (p *Processor) apply(record Record) error {
	next := Position{KafkaOffset: record.KafkaOffset + 1, FeedOffset: p.Position.FeedOffset}
	if record.FeedOffset <= p.Position.FeedOffset {
		p.Position = next
		return nil
	}
	next.FeedOffset = record.FeedOffset
	p.Position = next
	event, err := feedevent.Decode(record.Kind, record.Value)
	if errors.Is(err, feedevent.ErrInvalid) {
		p.Recorder.Invalid()
		return nil
	}
	return p.dispatch(event, record.Trigger)
}

func (p *Processor) dispatch(event feedevent.Event, trigger fire.Trigger) error {
	switch event.Kind {
	case feedevent.KindDetection:
		return p.Engine.Detect(event.Detection, trigger)
	case feedevent.KindUpdate:
		return p.Engine.Update(event.Key, event.Change, trigger)
	case feedevent.KindRetract:
		return p.Engine.Retract(event.Key, trigger)
	case feedevent.KindHeartbeat:
		p.Engine.Heartbeat(event.VirtualSecond)
	}
	return nil
}
