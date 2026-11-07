// Package config reads and validates the sensor-adapter settings. The values and
// their reasons are listed in services/sensor-adapter/README.md.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"example.com/akuanaktehat/sensor-adapter/internal/contract"
)

// Config holds validated settings. SensorToken is never logged.
type Config struct {
	HTTPAddr, SensorURL, SensorToken, CursorPath string
	Brokers                                      []string
	CriticalTopic, IngestTopic                   string
	RequestTimeout, Interval, MinGap             time.Duration
	StationRefresh, StatusInterval, StaleAfter   time.Duration
	OpenMin, OpenMax                             time.Duration
	FailureThreshold, PageSize                   int
	Limits                                       contract.Limits
}

// Load reads the environment and checks every bound.
func Load() (Config, error) {
	c := Config{HTTPAddr: value("HTTP_ADDR", ":8096"), SensorURL: strings.TrimRight(value("SENSOR_URL", "http://sensor-pantai:8080"), "/"),
		SensorToken: os.Getenv("SENSOR_TOKEN"), CursorPath: value("CURSOR_PATH", "/data/cursor"),
		Brokers: list(value("KAFKA_BROKERS", "kafka:9092")), CriticalTopic: value("KAFKA_CRITICAL_TOPIC", "bnpb.coastal.critical.v1"),
		IngestTopic: value("KAFKA_INGEST_TOPIC", "bnpb.ingest.raw.v1")}
	err := errors.Join(c.timing(), c.limits())
	if err != nil {
		return c, err
	}
	return c, c.check()
}

func (c *Config) timing() error {
	return errors.Join(
		durationField{"SENSOR_REQUEST_TIMEOUT", "2s", 100 * time.Millisecond, 30 * time.Second, &c.RequestTimeout}.parse(),
		durationField{"SENSOR_POLL_INTERVAL", "1s", 100 * time.Millisecond, time.Minute, &c.Interval}.parse(),
		durationField{"SENSOR_MIN_GAP", "200ms", 10 * time.Millisecond, 10 * time.Second, &c.MinGap}.parse(),
		durationField{"SENSOR_STATION_REFRESH", "10m", time.Minute, 24 * time.Hour, &c.StationRefresh}.parse(),
		durationField{"SENSOR_STATUS_INTERVAL", "30s", time.Second, 10 * time.Minute, &c.StatusInterval}.parse(),
		durationField{"SENSOR_STALE_AFTER", "90s", time.Second, time.Hour, &c.StaleAfter}.parse(),
		durationField{"SENSOR_BREAKER_OPEN_MIN", "5s", 100 * time.Millisecond, time.Minute, &c.OpenMin}.parse(),
		durationField{"SENSOR_BREAKER_OPEN_MAX", "60s", time.Second, 10 * time.Minute, &c.OpenMax}.parse(),
		countField{"SENSOR_BREAKER_FAILURES", "3", 1, 100, &c.FailureThreshold}.parse(),
		countField{"SENSOR_PAGE_SIZE", "500", 1, 1000, &c.PageSize}.parse(),
	)
}

func (c *Config) limits() error {
	c.Limits.FutureTolerance = time.Minute
	c.Limits.Qualities = map[string]bool{}
	for _, quality := range list(value("SENSOR_QUALITIES", "ok,suspect")) {
		c.Limits.Qualities[quality] = true
	}
	return errors.Join(
		float("SENSOR_SEA_LEVEL_MIN_M", "-20", &c.Limits.SeaLevelMin),
		float("SENSOR_SEA_LEVEL_MAX_M", "20", &c.Limits.SeaLevelMax),
		float("SENSOR_WAVE_MIN_M", "0", &c.Limits.WaveMin),
		float("SENSOR_WAVE_MAX_M", "30", &c.Limits.WaveMax),
		durationField{"SENSOR_FUTURE_TOLERANCE", "60s", 0, time.Hour, &c.Limits.FutureTolerance}.parse(),
	)
}

func (c Config) check() error {
	parsed, err := url.Parse(c.SensorURL)
	switch {
	case err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https"):
		return errors.New("SENSOR_URL must be an http(s) URL")
	case c.SensorToken == "":
		return errors.New("SENSOR_TOKEN is required")
	case len(c.Brokers) == 0:
		return errors.New("KAFKA_BROKERS is empty")
	case c.OpenMin > c.OpenMax || c.Limits.SeaLevelMin >= c.Limits.SeaLevelMax || c.Limits.WaveMin >= c.Limits.WaveMax:
		return errors.New("a minimum exceeds its maximum")
	case len(c.Limits.Qualities) == 0:
		return errors.New("SENSOR_QUALITIES is empty")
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

func float(key, fallback string, target *float64) error {
	parsed, err := strconv.ParseFloat(value(key, fallback), 64)
	if err != nil {
		return fmt.Errorf("%s must be a number", key)
	}
	*target = parsed
	return nil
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
