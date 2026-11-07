package config

import (
	"testing"
	"time"
)

func TestLoadAppliesDefaults(t *testing.T) {
	t.Setenv("SENSOR_TOKEN", "secret")

	c, err := Load()

	if err != nil || c.RequestTimeout != 2*time.Second || c.FailureThreshold != 3 || !c.Limits.Qualities["suspect"] ||
		c.Limits.WaveMax != 30 {
		t.Fatalf("config %+v err %v", c, err)
	}
}

func TestLoadRequiresToken(t *testing.T) {
	t.Setenv("SENSOR_TOKEN", "")

	_, err := Load()

	if err == nil {
		t.Fatal("missing token accepted")
	}
}

func TestLoadRejectsInvertedRange(t *testing.T) {
	t.Setenv("SENSOR_TOKEN", "secret")
	t.Setenv("SENSOR_WAVE_MIN_M", "40")

	_, err := Load()

	if err == nil {
		t.Fatal("wave min above max accepted")
	}
}

func TestLoadRejectsTimeoutOutOfRange(t *testing.T) {
	t.Setenv("SENSOR_TOKEN", "secret")
	t.Setenv("SENSOR_REQUEST_TIMEOUT", "1h")

	_, err := Load()

	if err == nil {
		t.Fatal("one hour timeout accepted")
	}
}

func TestLoadReadsQualityList(t *testing.T) {
	t.Setenv("SENSOR_TOKEN", "secret")
	t.Setenv("SENSOR_QUALITIES", "good, fair")

	c, _ := Load()

	if !c.Limits.Qualities["good"] || !c.Limits.Qualities["fair"] || c.Limits.Qualities["ok"] {
		t.Fatalf("qualities %v", c.Limits.Qualities)
	}
}
