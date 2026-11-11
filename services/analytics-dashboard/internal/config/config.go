package config

import (
	"errors"
	"net/url"
	"os"
	"time"
)

type Config struct {
	Addr, AggregatorURL, AnalyticsKey string
	Timeout                           time.Duration
}

// maxTimeout stays above the Aggregator's own summary deadline, so a slow GROUP BY
// across shards is answered rather than cut off here.
const maxTimeout = 15 * time.Second

func Load() (Config, error) {
	c := Config{
		Addr:          env("HTTP_ADDR", ":8095"),
		AggregatorURL: env("AGGREGATOR_URL", "http://aggregator-gateway:9000"),
		AnalyticsKey:  os.Getenv("ANALYTICS_KEY"),
	}
	if c.AnalyticsKey == "" {
		return c, errors.New("ANALYTICS_KEY is required")
	}
	if !validBaseURL(c.AggregatorURL) {
		return c, errors.New("invalid AGGREGATOR_URL")
	}
	timeout, err := time.ParseDuration(env("AGGREGATOR_TIMEOUT", "8s"))
	if err != nil || timeout <= 0 || timeout > maxTimeout {
		return c, errors.New("AGGREGATOR_TIMEOUT must be positive and at most 15s")
	}
	c.Timeout = timeout
	return c, nil
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func validBaseURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil &&
		u.RawQuery == "" && u.Fragment == ""
}
