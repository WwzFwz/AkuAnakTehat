package fire

import (
	"sort"
	"strconv"
)

// batch collects what changed since the last Drain.
type batch struct {
	detections map[string]*Detection
	groups     map[int64]*Group
	triggers   map[int64]Trigger
	dropped    map[int64]bool
	refs       map[string]int64
	late       int
}

func newBatch() *batch {
	return &batch{detections: map[string]*Detection{}, groups: map[int64]*Group{}, triggers: map[int64]Trigger{},
		dropped: map[int64]bool{}, refs: map[string]int64{}}
}

func (b *batch) markDetection(d *Detection) { b.detections[d.Key] = d }

// markGroup keeps the earliest trigger, so the measured latency of a batch is the
// latency of its oldest record.
func (b *batch) markGroup(g *Group, trigger Trigger) {
	b.groups[g.ID] = g
	delete(b.dropped, g.ID)
	current, seen := b.triggers[g.ID]
	if !seen || (!trigger.ReceivedAt.IsZero() && trigger.ReceivedAt.Before(current.ReceivedAt)) {
		b.triggers[g.ID] = trigger
	}
}

// Outgoing is one HazardEvent to send, in the order it must be sent.
type Outgoing struct {
	HazardID  string
	MessageID string
	Payload   []byte
	Trigger   Trigger
}

// Changes is everything one batch must store atomically with its offset.
type Changes struct {
	Detections     []Detection
	Groups         []GroupRecord
	DroppedGroups  []int64
	Outgoing       []Outgoing
	LateDetections int
	Clock          Clock
	NextGroup      int64
}

// Drain closes groups the watermark has passed, builds the HazardEvents of changed
// fires, and evicts closed state from memory. The caller must store the result
// before applying more records.
func (e *Engine) Drain() (Changes, error) {
	e.closeFinished()
	outgoing, err := e.emit()
	if err != nil {
		return Changes{}, err
	}
	changes := Changes{Detections: e.changedDetections(), Groups: e.changedGroups(), DroppedGroups: sortedIDs(e.batch.dropped),
		Outgoing: outgoing, LateDetections: e.batch.late, Clock: *e.clock, NextGroup: e.nextGroup}
	e.evict()
	e.batch = newBatch()
	return changes, nil
}

func (e *Engine) closeFinished() {
	for _, g := range e.groups {
		if g.Closed {
			continue
		}
		_, newest := g.span()
		if len(g.Members) == 0 || e.clock.ClosedBy(newest) {
			g.Closed = true
			e.batch.markGroup(g, Trigger{})
		}
	}
}

func (e *Engine) emit() ([]Outgoing, error) {
	var outgoing []Outgoing
	for _, id := range sortedGroupIDs(e.batch.groups) {
		g := e.batch.groups[id]
		if g.Ref == "" || (len(g.Members) == 0 && len(g.LastPayload) == 0) {
			continue
		}
		payload, hash, err := buildPayload(g, e.areas)
		if err != nil {
			return nil, err
		}
		if hash == g.LastHash {
			continue
		}
		g.Revision++
		g.LastHash, g.LastPayload = hash, payload
		outgoing = append(outgoing, Outgoing{HazardID: HazardID(g.Ref), Payload: payload, Trigger: e.batch.triggers[id],
			MessageID: "fire:" + g.Ref + ":" + strconv.FormatInt(g.Revision, 10)})
	}
	return outgoing, nil
}

func (e *Engine) changedDetections() []Detection {
	list := make([]Detection, 0, len(e.batch.detections))
	for _, d := range e.batch.detections {
		list = append(list, *d)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Key < list[j].Key })
	return list
}

func (e *Engine) changedGroups() []GroupRecord {
	list := make([]GroupRecord, 0, len(e.batch.groups))
	for _, id := range sortedGroupIDs(e.batch.groups) {
		list = append(list, e.batch.groups[id].record())
	}
	return list
}

// evict removes closed groups and old detections that are not in a group. Later
// corrections reload them through the Loader.
func (e *Engine) evict() {
	for id, g := range e.groups {
		if !g.Closed {
			continue
		}
		for _, d := range g.Members {
			e.index.remove(d)
			delete(e.detections, d.Key)
		}
		delete(e.groups, id)
	}
	for key, d := range e.detections {
		if d.Status != Included && d.Minute+LinkMinutes < e.clock.Watermark {
			delete(e.detections, key)
		}
	}
}

func sortedGroupIDs(groups map[int64]*Group) []int64 {
	ids := make([]int64, 0, len(groups))
	for id := range groups {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func sortedIDs(set map[int64]bool) []int64 {
	ids := make([]int64, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
