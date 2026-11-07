// Package config reads and validates the fire-processor settings.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds validated settings.
type Config struct {
	HTTPAddr      string
	SQLitePath    string
	Brokers       []string
	SourceTopic   string
	IngestTopic   string
	Lateness      time.Duration
	BatchSize     int
	StatsInterval time.Duration
}

// Load reads the environment and checks every bound.
func Load() (Config, error) {
	c := Config{
		HTTPAddr: value("HTTP_ADDR", ":8095"), SQLitePath: value("SQLITE_PATH", "/data/fire.db"),
		Brokers: list(value("KAFKA_BROKERS", "kafka:9092")), SourceTopic: value("KAFKA_SOURCE_TOPIC", "bnpb.satellite.raw.v1"),
		IngestTopic: value("KAFKA_INGEST_TOPIC", "bnpb.ingest.raw.v1"),
	}
	err := errors.Join(
		durationField{"FIRE_ALLOWED_LATENESS", "6h", time.Minute, 48 * time.Hour, &c.Lateness}.parse(),
		countField{"FIRE_BATCH_SIZE", "1000", 1, 20000, &c.BatchSize}.parse(),
		durationField{"FIRE_STATS_INTERVAL", "15s", time.Second, 10 * time.Minute, &c.StatsInterval}.parse(),
	)
	if err != nil {
		return c, err
	}
	if len(c.Brokers) == 0 || c.SourceTopic == c.IngestTopic {
		return c, errors.New("KAFKA_BROKERS must be set and the two topics must differ")
	}
	return c, nil
}

// LatenessMinutes is the allowed lateness in whole minutes of event time.
func (c Config) LatenessMinutes() int64 { return int64(c.Lateness / time.Minute) }

func value(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func list(raw string) []string {
	var items []string
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// durationField is one bounded duration setting.
type durationField struct {
	key, fallback string
	low, high     time.Duration
	target        *time.Duration
}

func (f durationField) parse() error {
	parsed, err := time.ParseDuration(value(f.key, f.fallback))
	if err != nil || parsed < f.low || parsed > f.high {
		return fmt.Errorf("%s must be a duration in [%s, %s]", f.key, f.low, f.high)
	}
	*f.target = parsed
	return nil
}

// countField is one bounded integer setting.
type countField struct {
	key, fallback string
	low, high     int
	target        *int
}

func (f countField) parse() error {
	parsed, err := strconv.Atoi(value(f.key, f.fallback))
	if err != nil || parsed < f.low || parsed > f.high {
		return fmt.Errorf("%s must be an integer in [%d, %d]", f.key, f.low, f.high)
	}
	*f.target = parsed
	return nil
}
