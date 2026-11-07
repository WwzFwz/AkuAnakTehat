package fire

import "testing"

func TestHazardIDMatchesContractExample(t *testing.T) {
	id := HazardID("fire-0a41c7")

	if id != "3d6579af-1817-554e-9074-8530f89a72e2" {
		t.Fatalf("hazard_id %s", id)
	}
}

func TestSeverityThresholds(t *testing.T) {
	cases := []struct {
		count int
		frp   int64
		want  string
	}{
		{2, 0, SeverityWaspada}, {6, 0, SeveritySiaga}, {2, 3000, SeveritySiaga}, {20, 0, SeverityAwas},
		{2, 10000, SeverityAwas}, {5, 2999, SeverityWaspada},
	}
	for _, c := range cases {
		if got := Severity(c.count, c.frp); got != c.want {
			t.Fatalf("Severity(%d, %d) = %s, want %s", c.count, c.frp, got, c.want)
		}
	}
}

func TestDistanceOfOneHundredthDegreeLatitude(t *testing.T) {
	km := DistanceKM(Point{0, 0}, Point{0.01, 0})

	if km < 1.111 || km > 1.112 {
		t.Fatalf("distance %f", km)
	}
}

func TestClockUsesMedianSatellite(t *testing.T) {
	clock := NewClock(60)
	clock.ObserveDetection("N", 1000)
	clock.ObserveDetection("N20", 1010)

	clock.ObserveDetection("N21", 5000)

	if clock.Watermark != 1010-60 {
		t.Fatalf("watermark %d", clock.Watermark)
	}
}

func TestClockHeartbeatDoesNotMoveWatermark(t *testing.T) {
	clock := NewClock(60)
	clock.ObserveHeartbeat(600)
	clock.ObserveDetection("N", 1000)

	clock.ObserveHeartbeat(600 + 30*60)

	if clock.Watermark != 1000-60 || clock.HeartbeatSecond != 600+30*60 {
		t.Fatalf("watermark %d heartbeat %d", clock.Watermark, clock.HeartbeatSecond)
	}
}

func TestClockWatermarkNeverMovesBack(t *testing.T) {
	clock := NewClock(60)
	clock.ObserveDetection("N", 1000)
	clock.ObserveDetection("N20", 1000)
	clock.ObserveDetection("N21", 1000)

	clock.ObserveDetection("N22", 10)

	if clock.Watermark != 1000-60 {
		t.Fatalf("watermark %d", clock.Watermark)
	}
}

func TestStragglerAfterSilentPeriodIsNotLate(t *testing.T) {
	clock := NewClock(360)
	clock.ObserveDetection("N", 1000)
	clock.ObserveHeartbeat(1000 * 60)

	clock.ObserveHeartbeat((1000 + 8*60) * 60)

	if clock.IsLate(1000 - 300) {
		t.Fatal("a report 300 minutes behind the newest detection was marked late after a silence")
	}
}

func TestRefIsStableForSameKeys(t *testing.T) {
	keys := []string{"a", "b"}

	first, second, salted := refFor(keys, 0), refFor(keys, 0), refFor(keys, 1)

	if first != second || first == salted || len(first) != len("fire-")+12 {
		t.Fatalf("refs %s %s %s", first, second, salted)
	}
}

func TestCentreDoesNotDependOnMemberOrder(t *testing.T) {
	g := newGroup(1)
	g.Ref = "fire-test"
	for i, lon := range []float64{100.166871, 100.166874, 100.166878, 100.166863, 100.166889, 100.166852} {
		d := &Detection{Key: string(rune('a' + i)), Satellite: "N", Minute: 10, Latitude: 0.1, Longitude: lon, Confidence: "n"}
		g.Members[d.Key] = d
	}
	first, _, _ := buildPayload(g, fixedArea("Riau"))

	for i := 0; i < 50; i++ {
		again, _, _ := buildPayload(g, fixedArea("Riau"))
		if string(again) != string(first) {
			t.Fatalf("payload changed between builds: %s vs %s", first, again)
		}
	}
}
