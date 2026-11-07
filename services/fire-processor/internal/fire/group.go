package fire

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
)

// Group is a set of connected included detections. It becomes a fire, and gets a
// Ref, the first time it holds two detections. A Ref never changes afterwards.
type Group struct {
	ID          int64
	Ref         string
	Members     map[string]*Detection
	Closed      bool
	Revision    int64
	LastHash    string
	LastPayload []byte
	MergedInto  string
}

// GroupRecord is the persisted form of a group without its members.
type GroupRecord struct {
	ID          int64
	Ref         string
	MinMinute   int64
	MaxMinute   int64
	Size        int
	Closed      bool
	Revision    int64
	LastHash    string
	LastPayload []byte
	MergedInto  string
	FireStatus  string
}

func newGroup(id int64) *Group { return &Group{ID: id, Members: map[string]*Detection{}} }

func (g *Group) record() GroupRecord {
	low, high := g.span()
	return GroupRecord{ID: g.ID, Ref: g.Ref, MinMinute: low, MaxMinute: high, Size: len(g.Members), Closed: g.Closed,
		Revision: g.Revision, LastHash: g.LastHash, LastPayload: g.LastPayload, MergedInto: g.MergedInto, FireStatus: g.status()}
}

// status is the fire_status of a fire, or empty for a group that is not a fire.
func (g *Group) status() string {
	if g.Ref == "" {
		return ""
	}
	return fireStatus(g)
}

func groupFrom(r GroupRecord) *Group {
	return &Group{ID: r.ID, Ref: r.Ref, Members: map[string]*Detection{}, Closed: r.Closed, Revision: r.Revision,
		LastHash: r.LastHash, LastPayload: r.LastPayload, MergedInto: r.MergedInto}
}

// span returns the oldest and newest member minute; an empty group spans nothing.
func (g *Group) span() (int64, int64) {
	low, high := int64(0), int64(0)
	first := true
	for _, d := range g.Members {
		if first || d.Minute < low {
			low = d.Minute
		}
		if first || d.Minute > high {
			high = d.Minute
		}
		first = false
	}
	return low, high
}

// sortedKeys lists member keys in byte order, the order of detection_keys.
func (g *Group) sortedKeys() []string {
	keys := make([]string, 0, len(g.Members))
	for key := range g.Members {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// olderThan orders groups by their oldest detection, then by key, so the oldest part
// of a fire keeps its identity after a split or merge.
func olderThan(a, b []*Detection) bool {
	ma, mb := oldest(a), oldest(b)
	if ma.Minute != mb.Minute {
		return ma.Minute < mb.Minute
	}
	return ma.Key < mb.Key
}

func oldest(members []*Detection) *Detection {
	best := members[0]
	for _, d := range members[1:] {
		if d.Minute < best.Minute || (d.Minute == best.Minute && d.Key < best.Key) {
			best = d
		}
	}
	return best
}

// refFor hashes the detections that formed the fire. salt only changes when the hash
// is already taken, which keeps identifiers unique and still deterministic.
func refFor(keys []string, salt int) string {
	text := strings.Join(keys, "\n")
	if salt > 0 {
		text += "\n#" + strconv.Itoa(salt)
	}
	sum := sha256.Sum256([]byte(text))
	return "fire-" + hex.EncodeToString(sum[:])[:12]
}

// components splits members into connected parts, oldest part first.
func components(members []*Detection) [][]*Detection {
	index := grid{}
	for _, d := range members {
		index.add(d)
	}
	seen := map[*Detection]bool{}
	var parts [][]*Detection
	for _, start := range sortedByKey(members) {
		if seen[start] {
			continue
		}
		parts = append(parts, reach(start, index, seen))
	}
	sort.SliceStable(parts, func(i, j int) bool { return olderThan(parts[i], parts[j]) })
	return parts
}

// reach collects everything connected to start, breadth first.
func reach(start *Detection, index grid, seen map[*Detection]bool) []*Detection {
	part := []*Detection{start}
	seen[start] = true
	for i := 0; i < len(part); i++ {
		for _, next := range index.linkedTo(part[i]) {
			if !seen[next] {
				seen[next] = true
				part = append(part, next)
			}
		}
	}
	return part
}

func sortedByKey(members []*Detection) []*Detection {
	sorted := append([]*Detection(nil), members...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Key < sorted[j].Key })
	return sorted
}
