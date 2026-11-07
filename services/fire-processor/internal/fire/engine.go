package fire

import (
	"sort"
	"time"
)

// Loader reads state that was evicted from memory after its group closed.
type Loader interface {
	Detection(key string) (Detection, bool, error)
	Group(id int64) (GroupRecord, []Detection, error)
	RefTaken(ref string) (bool, error)
}

// Areas names the province nearest to a point.
type Areas interface {
	Nearest(lat, lon float64) string
}

// Trigger describes the raw record that caused a change, for latency and tracing.
type Trigger struct {
	ReceivedAt    time.Time
	CorrelationID string
	TraceParent   string
}

// Snapshot is the open state restored from storage at start.
type Snapshot struct {
	Clock      *Clock
	NextGroup  int64
	Groups     []GroupRecord
	Detections []Detection
}

// Engine holds the open groups in memory. Callers apply records in offset order,
// then Drain the changes and store them in one transaction with the offset.
type Engine struct {
	clock      *Clock
	detections map[string]*Detection
	groups     map[int64]*Group
	index      grid
	nextGroup  int64
	loader     Loader
	areas      Areas
	batch      *batch
}

// NewEngine restores a snapshot. Members are linked back to their groups here.
func NewEngine(snapshot Snapshot, loader Loader, areas Areas) *Engine {
	e := &Engine{clock: snapshot.Clock, detections: map[string]*Detection{}, groups: map[int64]*Group{}, index: grid{},
		nextGroup: max(1, snapshot.NextGroup), loader: loader, areas: areas, batch: newBatch()}
	for _, record := range snapshot.Groups {
		e.groups[record.ID] = groupFrom(record)
	}
	for i := range snapshot.Detections {
		e.adopt(snapshot.Detections[i])
	}
	return e
}

// adopt puts a stored detection back into memory and into its group and the index.
func (e *Engine) adopt(stored Detection) *Detection {
	d := &stored
	e.detections[d.Key] = d
	if g, open := e.groups[d.Group]; open && d.Status == Included {
		g.Members[d.Key] = d
		e.index.add(d)
	}
	return d
}

// Watermark is the current event-time watermark in Unix minutes.
func (e *Engine) Watermark() int64 { return e.clock.Watermark }

// Heartbeat moves event time on while satellites are silent.
func (e *Engine) Heartbeat(virtualSecond int64) { e.clock.ObserveHeartbeat(virtualSecond) }

// Detect applies a detection event. A detection seen before is counted once, so a
// repeated event changes nothing.
func (e *Engine) Detect(d Detection, trigger Trigger) error {
	known, err := e.known(d.Key)
	if err != nil || known {
		return err
	}
	d.Status, d.Group = statusFor(d.Confidence), 0
	if d.Status == Included && e.clock.IsLate(d.Minute) {
		d.Status = Late
		e.batch.late++
	}
	e.clock.ObserveDetection(d.Satellite, d.Minute)
	stored := &d
	e.detections[d.Key] = stored
	e.batch.markDetection(stored)
	if stored.Status == Included {
		return e.include(stored, trigger)
	}
	return nil
}

func (e *Engine) known(key string) (bool, error) {
	if _, inMemory := e.detections[key]; inMemory {
		return true, nil
	}
	_, found, err := e.loader.Detection(key)
	return found, err
}

// Update applies new FRP or confidence values to a known detection.
func (e *Engine) Update(key string, change Change, trigger Trigger) error {
	d, err := e.find(key)
	if err != nil || d == nil || d.Status == Retracted {
		return err
	}
	e.batch.markDetection(d)
	if change.FRPHundredths != nil {
		d.FRPHundredths = *change.FRPHundredths
		e.touchGroup(d.Group, trigger)
	}
	if change.Confidence == nil {
		return nil
	}
	return e.reconfirm(d, *change.Confidence, trigger)
}

// reconfirm handles a confidence change that may move a detection in or out of fires.
func (e *Engine) reconfirm(d *Detection, confidence string, trigger Trigger) error {
	d.Confidence = confidence
	wanted := statusFor(confidence)
	switch {
	case d.Status == Included && wanted == Excluded:
		d.Status = Excluded
		return e.detach(d, trigger)
	case d.Status == Excluded && wanted == Included && e.clock.IsLate(d.Minute):
		d.Status = Late
		e.batch.late++
	case d.Status == Excluded && wanted == Included:
		d.Status = Included
		return e.include(d, trigger)
	case d.Status == Included:
		e.touchGroup(d.Group, trigger)
	}
	return nil
}

// Retract withdraws a detection. Its fire is recomputed and may shrink or split.
func (e *Engine) Retract(key string, trigger Trigger) error {
	d, err := e.find(key)
	if err != nil || d == nil || d.Status == Retracted {
		return err
	}
	e.batch.markDetection(d)
	wasIncluded := d.Status == Included
	d.Status = Retracted
	if wasIncluded {
		return e.detach(d, trigger)
	}
	return nil
}

// find returns a detection from memory, reloading it and its closed group if needed.
func (e *Engine) find(key string) (*Detection, error) {
	if d, ok := e.detections[key]; ok {
		return d, nil
	}
	stored, found, err := e.loader.Detection(key)
	if err != nil || !found {
		return nil, err
	}
	if stored.Status == Included && stored.Group != 0 {
		if err = e.reopen(stored.Group); err != nil {
			return nil, err
		}
		return e.detections[key], nil
	}
	return e.adopt(stored), nil
}

// reopen loads a closed group so a late correction can still change its fire.
func (e *Engine) reopen(id int64) error {
	if _, open := e.groups[id]; open {
		return nil
	}
	record, members, err := e.loader.Group(id)
	if err != nil {
		return err
	}
	e.groups[id] = groupFrom(record)
	for _, member := range members {
		e.adopt(member)
	}
	return nil
}

// linkedGroups returns the ids of open groups connected to d, in id order.
func (e *Engine) linkedGroups(d *Detection) []int64 {
	set := map[int64]bool{}
	for _, other := range e.index.linkedTo(d) {
		set[other.Group] = true
	}
	ids := make([]int64, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// OpenGroups is the number of groups held in memory.
func (e *Engine) OpenGroups() int { return len(e.groups) }
