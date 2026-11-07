// Command catalog-loader sends a historical earthquake catalog, or a generated one,
// to Kafka. It runs as a Job and can be rerun: identical records keep their IDs.
package main

import (
	"context"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/adapter/outbound/kafka"
	"example.com/akuanaktehat/aggregator/internal/domain/hazard"
	"example.com/akuanaktehat/aggregator/internal/worker/catalogload"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

type options struct {
	file, format, columns, spike string
	count                        int
	seed                         uint64
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "catalog-loader")
	if err := run(logger); err != nil {
		logger.Error("catalog_load_failed", "reason", err.Error())
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	opts := parseOptions()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	records, err := loadRecords(opts)
	if err != nil {
		return err
	}
	producer, err := kafka.NewCatalogProducer(strings.Split(envOr("KAFKA_BROKERS", "kafka:9092"), ","))
	if err != nil {
		return err
	}
	defer producer.Close()
	correlationID, err := hazard.UUID()
	if err != nil {
		return err
	}
	started := time.Now()
	if err = producer.Send(ctx, records, correlationID); err != nil {
		return err
	}
	logger.Info("catalog_sent", "records", len(records), "correlation_id", correlationID, "elapsed_ms", time.Since(started).Milliseconds())
	return nil
}

func parseOptions() options {
	var opts options
	flag.StringVar(&opts.file, "file", "", "catalog file; empty generates a synthetic catalog")
	flag.StringVar(&opts.format, "format", "jsonl", "json, jsonl, or csv")
	flag.StringVar(&opts.columns, "columns", "", "CSV mapping such as event_id=id,magnitude=mag")
	flag.IntVar(&opts.count, "count", 50000, "number of synthetic earthquakes")
	flag.Uint64Var(&opts.seed, "seed", 1, "seed of the synthetic catalog")
	flag.StringVar(&opts.spike, "spike-region", "", "put every synthetic earthquake in this region within the last hour")
	flag.Parse()
	return opts
}

func loadRecords(opts options) ([]catalogload.Record, error) {
	if opts.file == "" {
		return catalogload.Generate(opts.count, opts.seed, time.Now().UTC(), opts.spike)
	}
	file, err := os.Open(opts.file)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	columns, err := parseColumns(opts.columns)
	if err != nil {
		return nil, err
	}
	return catalogload.Read(file, opts.format, columns)
}

func parseColumns(text string) (map[string]string, error) {
	columns := map[string]string{}
	if text == "" {
		return columns, nil
	}
	for _, pair := range strings.Split(text, ",") {
		field, column, ok := strings.Cut(pair, "=")
		if !ok || field == "" || column == "" {
			return nil, errors.New("columns must look like field=column,field=column")
		}
		columns[strings.TrimSpace(field)] = strings.TrimSpace(column)
	}
	return columns, nil
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
