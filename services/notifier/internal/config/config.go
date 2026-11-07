package config

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Address, SQLitePath, Topic, DLQ, Group string
	Brokers                                []string
	Timeout                                time.Duration
	Attempts                               int
	Alerts                                 Alerts
}

// Alerts configures the critical path and the alert stream of docs/api/alerts.md.
type Alerts struct {
	CriticalTopic, CriticalGroup      string
	PublicKeyFile, Issuer, Audience   string
	Leeway, Window, Resend, Heartbeat time.Duration
	RegularBatch                      int
}

func Load() (Config, error) {
	c := Config{Address: value("HTTP_ADDR", ":8092"), SQLitePath: value("SQLITE_PATH", "/data/processed.db"), Topic: value("KAFKA_TOPIC", "bnpb.hazard-events.v1"), DLQ: value("KAFKA_DLQ_TOPIC", "bnpb.hazard-events.v1.dlq"), Group: value("KAFKA_GROUP_ID", "notifier"), Brokers: strings.Split(value("KAFKA_BROKERS", "kafka:9092"), ",")}
	var err error
	c.Timeout, err = time.ParseDuration(value("PROCESS_TIMEOUT", "2s"))
	if err != nil || c.Timeout < time.Millisecond || c.Timeout > 5*time.Second {
		return c, errors.New("invalid PROCESS_TIMEOUT (1ms..5s)")
	}
	c.Attempts, err = strconv.Atoi(value("MAX_ATTEMPTS", "3"))
	if err != nil || c.Attempts < 1 || c.Attempts > 5 {
		return c, errors.New("invalid MAX_ATTEMPTS (1..5)")
	}
	if c.Alerts, err = loadAlerts(); err != nil {
		return c, err
	}
	if c.Topic == c.DLQ {
		return c, errors.New("source and DLQ topics must differ")
	}
	for i, b := range c.Brokers {
		c.Brokers[i] = strings.TrimSpace(b)
		if c.Brokers[i] == "" {
			return c, errors.New("empty Kafka broker")
		}
	}
	return c, nil
}
func value(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func loadAlerts() (Alerts, error) {
	a := Alerts{CriticalTopic: value("KAFKA_CRITICAL_TOPIC", "bnpb.coastal.critical.v1"),
		CriticalGroup: value("KAFKA_CRITICAL_GROUP_ID", "bnpb-notifier-critical"), PublicKeyFile: os.Getenv("JWT_PUBLIC_KEY_FILE"),
		Issuer: value("JWT_ISSUER", "bnpb-auth"), Audience: value("JWT_AUDIENCE", "bnpb-api")}
	bounds := []struct {
		key, fallback string
		low, high     time.Duration
		target        *time.Duration
	}{
		{"JWT_LEEWAY", "60s", 0, 5 * time.Minute, &a.Leeway},
		{"ALERT_WINDOW", "6h", time.Minute, 7 * 24 * time.Hour, &a.Window},
		{"ALERT_RESEND_INTERVAL", "3s", 500 * time.Millisecond, time.Minute, &a.Resend},
		{"ALERT_HEARTBEAT_INTERVAL", "15s", time.Second, 5 * time.Minute, &a.Heartbeat},
	}
	for _, b := range bounds {
		parsed, err := time.ParseDuration(value(b.key, b.fallback))
		if err != nil || parsed < b.low || parsed > b.high {
			return a, errors.New("invalid " + b.key)
		}
		*b.target = parsed
	}
	batch, err := strconv.Atoi(value("ALERT_REGULAR_BATCH", "20"))
	if err != nil || batch < 1 || batch > 500 {
		return a, errors.New("invalid ALERT_REGULAR_BATCH (1..500)")
	}
	a.RegularBatch = batch
	return a, nil
}
