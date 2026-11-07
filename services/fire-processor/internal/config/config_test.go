package config

import (
	"testing"
	"time"
)

func TestLoadAppliesDefaults(t *testing.T) {
	c, err := Load()

	if err != nil || c.Lateness != 6*time.Hour || c.LatenessMinutes() != 360 || c.SourceTopic != "bnpb.satellite.raw.v1" {
		t.Fatalf("config %+v err %v", c, err)
	}
}

func TestLoadRejectsLatenessOutOfRange(t *testing.T) {
	t.Setenv("FIRE_ALLOWED_LATENESS", "72h")

	_, err := Load()

	if err == nil {
		t.Fatal("72h lateness accepted")
	}
}

func TestLoadRejectsSameSourceAndIngestTopic(t *testing.T) {
	t.Setenv("KAFKA_INGEST_TOPIC", "bnpb.satellite.raw.v1")

	_, err := Load()

	if err == nil {
		t.Fatal("same topics accepted")
	}
}
