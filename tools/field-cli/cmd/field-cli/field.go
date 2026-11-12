package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"example.com/akuanaktehat/field-cli/internal/client"
	"example.com/akuanaktehat/field-cli/internal/report"
)

func runReport(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	conn, err := addConnectionFlags(fs)
	if err != nil {
		return err
	}
	spoolDir := fs.String("spool-dir", defaultSpoolDir(), "directory that keeps reports until they are accepted")
	r, err := reportFlags(fs, args)
	if err != nil {
		return err
	}
	spool, err := report.OpenSpool(*spoolDir)
	if err != nil {
		return err
	}
	if err := spool.Save(r); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "report_id %s saved\n", r.ReportID)
	api, err := newAPIClient(conn)
	if err != nil {
		return err
	}
	if err := api.SendReport(context.Background(), r); err != nil {
		return pendingError(r.ReportID, err)
	}
	_, _ = fmt.Fprintf(stdout, "report_id %s accepted\n", r.ReportID)
	return spool.MarkAccepted(r.ReportID)
}

// reportFlags reads the report fields. observed_at defaults to now.
func reportFlags(fs *flag.FlagSet, args []string) (report.Report, error) {
	category := fs.String("category", "", "damage, casualty, evacuation, logistics, or other")
	area := fs.String("area", "", "area name, 1 to 200 characters")
	lat := fs.Float64("lat", 0, "latitude, -90 to 90")
	lon := fs.Float64("lon", 0, "longitude, -180 to 180")
	description := fs.String("description", "", "what was seen, 1 to 4000 characters")
	observed := fs.String("observed-at", "", "RFC 3339 time of the observation; now when empty")
	hazardID := fs.String("hazard-id", "", "related HazardEvent UUID, optional")
	if err := fs.Parse(args); err != nil {
		return report.Report{}, err
	}
	if fs.NArg() != 0 {
		return report.Report{}, errors.New("report does not accept positional arguments")
	}
	id, err := report.NewID()
	if err != nil {
		return report.Report{}, err
	}
	if *observed == "" {
		*observed = time.Now().UTC().Format(time.RFC3339)
	}
	return report.Report{ReportID: id, ObservedAt: *observed, Category: *category, AreaName: *area,
		Latitude: *lat, Longitude: *lon, Description: *description, HazardID: *hazardID}, nil
}

func runResend(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("resend", flag.ContinueOnError)
	fs.SetOutput(stderr)
	conn, err := addConnectionFlags(fs)
	if err != nil {
		return err
	}
	spoolDir := fs.String("spool-dir", defaultSpoolDir(), "directory that keeps reports until they are accepted")
	if err := fs.Parse(args); err != nil {
		return err
	}
	spool, err := report.OpenSpool(*spoolDir)
	if err != nil {
		return err
	}
	api, err := newAPIClient(conn)
	if err != nil {
		return err
	}
	sent, err := api.SendPending(context.Background(), spool)
	_, _ = fmt.Fprintf(stdout, "%d report(s) accepted\n", sent)
	return err
}

func pendingError(reportID string, err error) error {
	if client.IsRetryable(err) {
		return fmt.Errorf("report %s stays in the spool; send it again with field-cli resend: %w", reportID, err)
	}
	return fmt.Errorf("report %s was refused: %w", reportID, err)
}

func defaultSpoolDir() string {
	if dir := envOr("FIELD_CLI_SPOOL_DIR", ""); dir != "" {
		return dir
	}
	if base, err := os.UserConfigDir(); err == nil {
		return filepath.Join(base, "field-cli", "reports")
	}
	return filepath.Join(".", "field-cli-reports")
}

func runAlerts(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("alerts", flag.ContinueOnError)
	fs.SetOutput(stderr)
	conn, err := addConnectionFlags(fs)
	if err != nil {
		return err
	}
	deviceID := fs.String("device-id", envOr("FIELD_CLI_DEVICE_ID", ""), "ID of this device, 1-64 of [A-Za-z0-9._-]")
	receiptsFile := fs.String("receipts-file", "", "append one JSON line per receipt to this file for reconciliation")
	if err := fs.Parse(args); err != nil {
		return err
	}
	api, err := newAPIClient(conn)
	if err != nil {
		return err
	}
	log, closeLog, err := openReceiptLog(*receiptsFile)
	if err != nil {
		return err
	}
	defer closeLog()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = api.StreamAlerts(ctx, client.StreamConfig{DeviceID: *deviceID, OnAlert: printAlert(stdout), OnReceipt: log.record(stderr)})
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func printAlert(stdout io.Writer) func(client.Alert) error {
	return func(a client.Alert) error {
		_, err := fmt.Fprintf(stdout, "%s\n", a.Raw)
		return err
	}
}

// receiptLog appends receipts as JSON lines; a nil writer only reports failures.
type receiptLog struct {
	mu sync.Mutex
	w  io.Writer
}

func openReceiptLog(path string) (*receiptLog, func(), error) {
	if path == "" {
		return &receiptLog{}, func() {}, nil
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, nil, fmt.Errorf("opening receipts file: %w", err)
	}
	return &receiptLog{w: file}, func() { _ = file.Close() }, nil
}

func (l *receiptLog) record(stderr io.Writer) func(client.Alert, client.Receipt, error) {
	return func(a client.Alert, r client.Receipt, err error) {
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "receipt for alert %d failed and is retried on the next resend: %v\n", a.AlertID, err)
			return
		}
		if l.w == nil {
			return
		}
		line, _ := json.Marshal(map[string]any{"alert_id": a.AlertID, "hazard_id": a.HazardID, "path": a.Path,
			"severity": a.Severity, "received_at": a.ReceivedAt, "device_id": r.DeviceID,
			"first_receipt": r.FirstReceipt, "receipt_at": time.Now().UTC().Format(time.RFC3339Nano)})
		l.mu.Lock()
		defer l.mu.Unlock()
		_, _ = fmt.Fprintf(l.w, "%s\n", line)
	}
}
