package config

import "testing"

func setRequired(t *testing.T) {
	t.Setenv("SATELLITE_BASE_URL", "https://feed.example/")
	t.Setenv("SATELLITE_TOKEN", "secret")
}

func TestLoadAppliesDefaults(t *testing.T) {
	setRequired(t)

	c, err := Load()

	if err != nil || c.FeedURL != "https://feed.example" || c.BatchSize != 500 || c.Topic != "bnpb.satellite.raw.v1" {
		t.Fatalf("config %+v err %v", c, err)
	}
}

func TestLoadRequiresToken(t *testing.T) {
	setRequired(t)
	t.Setenv("SATELLITE_TOKEN", "")

	_, err := Load()

	if err == nil {
		t.Fatal("missing token accepted")
	}
}

func TestLoadRejectsBatchOutOfRange(t *testing.T) {
	setRequired(t)
	t.Setenv("FEED_BATCH_SIZE", "0")

	_, err := Load()

	if err == nil {
		t.Fatal("batch size 0 accepted")
	}
}

func TestLoadRejectsBackoffMinAboveMax(t *testing.T) {
	setRequired(t)
	t.Setenv("FEED_BACKOFF_MIN", "50s")
	t.Setenv("FEED_BACKOFF_MAX", "10s")

	_, err := Load()

	if err == nil {
		t.Fatal("inverted backoff accepted")
	}
}
