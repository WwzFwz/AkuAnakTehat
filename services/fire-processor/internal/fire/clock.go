package fire

import (
	"math"
	"sort"
)

// noWatermark is the watermark before any detection: nothing can be late yet.
const noWatermark = math.MinInt64 / 2

// Clock tracks event time as the detections report it, never the wall clock of BNPB
// and never the feed's own virtual clock.
//
// The event clock is the median of the newest detection minute of each satellite.
// The median ignores one satellite whose clock runs ahead and one that went quiet.
// The watermark is that minute minus the allowed lateness and never moves back.
//
// Heartbeats do not move the watermark. On the practice feed, reports of a pass keep
// arriving after the satellites fall silent, up to about five hours behind the newest
// detection, and virtual_now differs from detection time by hours in both
// directions. Moving the watermark with heartbeats marked those reports late.
type Clock struct {
	SatelliteMax    map[string]int64 `json:"satellite_max"`
	HeartbeatSecond int64            `json:"heartbeat_second"`
	Watermark       int64            `json:"watermark"`
	LatenessMinutes int64            `json:"-"`
}

// NewClock starts with no detections seen.
func NewClock(latenessMinutes int64) *Clock {
	return &Clock{SatelliteMax: map[string]int64{}, Watermark: noWatermark, LatenessMinutes: latenessMinutes}
}

// IsLate reports whether a detection at minute is behind the watermark.
func (c *Clock) IsLate(minute int64) bool { return minute < c.Watermark }

// ObserveDetection moves the satellite's newest minute forward.
func (c *Clock) ObserveDetection(satellite string, minute int64) {
	if current, seen := c.SatelliteMax[satellite]; !seen || minute > current {
		c.SatelliteMax[satellite] = minute
	}
	c.Watermark = max(c.Watermark, c.eventMinute()-c.LatenessMinutes)
}

// ObserveHeartbeat records the feed's virtual time in Unix seconds, for the
// watermark lag gauge only.
func (c *Clock) ObserveHeartbeat(second int64) {
	c.HeartbeatSecond = max(c.HeartbeatSecond, second)
}

// eventMinute is the median satellite maximum; with an even count the lower middle
// value is used, so a single fast clock never decides alone.
func (c *Clock) eventMinute() int64 {
	values := make([]int64, 0, len(c.SatelliteMax))
	for _, minute := range c.SatelliteMax {
		values = append(values, minute)
	}
	sort.Slice(values, func(i, j int) bool { return values[i] > values[j] })
	return values[len(values)/2]
}

// ClosedBy reports whether a group whose newest detection is at maxMinute can no
// longer gain members: any detection that is not late is more than LinkMinutes away.
func (c *Clock) ClosedBy(maxMinute int64) bool {
	return maxMinute+LinkMinutes < c.Watermark
}
