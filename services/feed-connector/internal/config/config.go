// Package config reads and validates the feed-connector settings.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds validated settings. FeedToken is never logged.
type Config struct {
	HTTPAddr        string
	FeedURL         string
	FeedToken       string
	Brokers         []string
	Topic           string
	TransactionalID string
	StartOffset     int64
	BatchSize       int
	FlushInterval   time.Duration
	IdleTimeout     time.Duration
	BackoffMin      time.Duration
	BackoffMax      time.Duration
	SessionInterval time.Duration
	IngestTopic     string
	StatusInterval  time.Duration
	StaleAfter      time.Duration
	DownAfter       time.Duration
}

// Load reads the environment. Every bound is checked here so the rest of the code
// can trust its inputs.
func Load() (Config, error) {
	c := Config{
		HTTPAddr: value("HTTP_ADDR", ":8094"), FeedURL: strings.TrimRight(value("SATELLITE_BASE_URL", ""), "/"),
		FeedToken: os.Getenv("SATELLITE_TOKEN"), Brokers: list(value("KAFKA_BROKERS", "kafka:9092")),
		Topic: value("KAFKA_TOPIC", "bnpb.satellite.raw.v1"), TransactionalID: value("KAFKA_TRANSACTIONAL_ID", "bnpb-feed-connector"),
		IngestTopic: value("KAFKA_INGEST_TOPIC", "bnpb.ingest.raw.v1"),
	}
	parsers := []error{
		offsetField{"FEED_START_OFFSET", "0", 0, 1 << 62, &c.StartOffset}.parse(),
		countField{"FEED_BATCH_SIZE", "500", 1, 5000, &c.BatchSize}.parse(),
		durationField{"FEED_FLUSH_INTERVAL", "200ms", time.Millisecond, 10 * time.Second, &c.FlushInterval}.parse(),
		durationField{"FEED_IDLE_TIMEOUT", "90s", time.Second, 10 * time.Minute, &c.IdleTimeout}.parse(),
		durationField{"FEED_BACKOFF_MIN", "1s", 10 * time.Millisecond, time.Minute, &c.BackoffMin}.parse(),
		durationField{"FEED_BACKOFF_MAX", "30s", time.Second, 10 * time.Minute, &c.BackoffMax}.parse(),
		durationField{"FEED_SESSION_INTERVAL", "15s", time.Second, 10 * time.Minute, &c.SessionInterval}.parse(),
		durationField{"FEED_STATUS_INTERVAL", "30s", time.Second, 10 * time.Minute, &c.StatusInterval}.parse(),
		durationField{"FEED_STALE_AFTER", "90s", time.Second, time.Hour, &c.StaleAfter}.parse(),
		durationField{"FEED_DOWN_AFTER", "5m", time.Second, 24 * time.Hour, &c.DownAfter}.parse(),
	}
	if err := errors.Join(parsers...); err != nil {
		return c, err
	}
	return c, c.check()
}

func (c Config) check() error {
	parsed, err := url.Parse(c.FeedURL)
	switch {
	case c.FeedURL == "" || err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http"):
		return errors.New("SATELLITE_BASE_URL must be an http(s) URL")
	case c.FeedToken == "":
		return errors.New("SATELLITE_TOKEN is required")
	case len(c.Brokers) == 0:
		return errors.New("KAFKA_BROKERS is empty")
	case c.BackoffMin > c.BackoffMax:
		return errors.New("FEED_BACKOFF_MIN exceeds FEED_BACKOFF_MAX")
	case c.StaleAfter > c.DownAfter:
		return errors.New("FEED_STALE_AFTER exceeds FEED_DOWN_AFTER")
	case c.IngestTopic == c.Topic:
		return errors.New("KAFKA_INGEST_TOPIC must differ from KAFKA_TOPIC")
	}
	return nil
}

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

// offsetField is one bounded 64-bit integer setting.
type offsetField struct {
	key, fallback string
	low, high     int64
	target        *int64
}

func (f offsetField) parse() error {
	parsed, err := strconv.ParseInt(value(f.key, f.fallback), 10, 64)
	if err != nil || parsed < f.low || parsed > f.high {
		return fmt.Errorf("%s must be an integer in [%d, %d]", f.key, f.low, f.high)
	}
	*f.target = parsed
	return nil
}
