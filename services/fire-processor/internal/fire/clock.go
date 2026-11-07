package fire

import (
	"math"
	"sort"
)

// noWatermark is the watermark before any detection: nothing can be late yet.
const noWatermark = math.MinInt64 / 2

// Clock tracks event time as the feed reports it, never the wall clock of BNPB.
//
// The event clock is the median of the newest detection minute of each satellite.
// The median ignores one satellite whose clock runs ahead and one that went quiet.
// Satellites are silent between passes, so heartbeats move the clock on: the virtual
// time that passed since the last detection is added until data arrives again.
// The watermark never moves back.
type Clock struct {
	SatelliteMax    map[string]int64 `json:"satellite_max"`
	HeartbeatSecond int64            `json:"heartbeat_second"`
	HeartbeatAtData int64            `json:"heartbeat_at_data"`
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
	c.HeartbeatAtData = c.HeartbeatSecond
	c.advance()
}

// ObserveHeartbeat records the feed's virtual time in Unix seconds.
func (c *Clock) ObserveHeartbeat(second int64) {
	if second <= c.HeartbeatSecond {
		return
	}
	if c.HeartbeatSecond == 0 {
		c.HeartbeatAtData = second
	}
	c.HeartbeatSecond = second
	c.advance()
}

func (c *Clock) advance() {
	if len(c.SatelliteMax) == 0 {
		return
	}
	idle := max(0, c.HeartbeatSecond-c.HeartbeatAtData) / 60
	candidate := c.eventMinute() + idle - c.LatenessMinutes
	c.Watermark = max(c.Watermark, candidate)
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
