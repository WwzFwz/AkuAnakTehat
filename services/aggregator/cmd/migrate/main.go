// Command migrate applies the schema to every shard primary and exits. It runs as a
// Job before the Aggregator, so instances never race to migrate during a rolling update.
package main

import (
	"context"
	"example.com/akuanaktehat/aggregator/internal/adapter/outbound/postgres"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const (
	attempts     = 60
	attemptDelay = 5 * time.Second
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "aggregator-migrate")
	if err := run(logger); err != nil {
		logger.Error("migration_failed", "reason", err.Error())
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	for i := 1; ; i++ {
		url := os.Getenv(fmt.Sprintf("SHARD_%d_DATABASE_URL", i))
		if url == "" {
			if i == 1 {
				return fmt.Errorf("SHARD_1_DATABASE_URL is required")
			}
			return nil
		}
		if err := migrateWithRetry(ctx, url, fmt.Sprintf("shard-%d", i), logger); err != nil {
			return err
		}
	}
}

// migrateWithRetry waits for a shard that is still electing its primary.
func migrateWithRetry(ctx context.Context, url, shard string, logger *slog.Logger) error {
	var err error
	for attempt := 1; attempt <= attempts; attempt++ {
		if err = postgres.Migrate(ctx, url, 10*time.Second); err == nil {
			logger.Info("migration_applied", "unit", shard)
			return nil
		}
		logger.Warn("migration_retry", "unit", shard, "attempt", attempt, "reason", err.Error())
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(attemptDelay):
		}
	}
	return fmt.Errorf("%s: %w", shard, err)
}
