package alerts

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"example.com/akuanaktehat/notifier/internal/dedup"
)

func openStore(t *testing.T) *Store {
	t.Helper()
	db, err := dedup.Open(context.Background(), filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store, err := Open(context.Background(), db.DB)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

var now = time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)

func alert(hazard, severity, path string) Alert {
	return Alert{HazardID: hazard, Severity: severity, Path: path, ReceivedAt: now, CreatedAt: now, Hazard: []byte(`{}`)}
}

func TestSameHazardAndSeverityIsStoredOnce(t *testing.T) {
	store := openStore(t)
	_, first, _ := store.Add(context.Background(), alert("h1", "AWAS", PathCritical))

	_, second, err := store.Add(context.Background(), alert("h1", "AWAS", PathRegular))

	if err != nil || !first || second {
		t.Fatalf("first %v second %v err %v", first, second, err)
	}
}

func TestPendingExcludesAlertsTheDeviceConfirmed(t *testing.T) {
	store := openStore(t)
	a, _, _ := store.Add(context.Background(), alert("h1", "AWAS", PathCritical))
	_, _, _ = store.Add(context.Background(), alert("h2", "AWAS", PathCritical))
	_, _, _ = store.Receipt(context.Background(), a.ID, "dev-1", "field-team")

	pending, err := store.Pending(context.Background(), "dev-1", now.Add(-time.Hour), 10)

	if err != nil || len(pending) != 1 || pending[0].HazardID != "h2" {
		t.Fatalf("pending %+v err %v", pending, err)
	}
}

func TestOnlyTheFirstReceiptCountsAsDelivery(t *testing.T) {
	store := openStore(t)
	a, _, _ := store.Add(context.Background(), alert("h1", "AWAS", PathCritical))
	_, first, _ := store.Receipt(context.Background(), a.ID, "dev-1", "field-team")

	_, again, _ := store.Receipt(context.Background(), a.ID, "dev-1", "field-team")
	_, other, _ := store.Receipt(context.Background(), a.ID, "dev-2", "field-team")

	if !first || again || other {
		t.Fatalf("first %v again %v other %v", first, again, other)
	}
}

func TestReceiptForUnknownAlertIsNotFound(t *testing.T) {
	store := openStore(t)

	_, _, err := store.Receipt(context.Background(), 99, "dev-1", "field-team")

	if err != ErrNotFound {
		t.Fatalf("err %v", err)
	}
}

func TestRaisePublishesOnlyNewAlerts(t *testing.T) {
	store := openStore(t)
	hub := NewHub()
	updates, leave := hub.Subscribe(4)
	defer leave()
	raiser := &Raiser{Store: store, Hub: hub, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
	_, _ = raiser.Raise(context.Background(), alert("h1", "AWAS", PathCritical), "c")

	_, _ = raiser.Raise(context.Background(), alert("h1", "AWAS", PathRegular), "c")

	if len(updates) != 1 {
		t.Fatalf("published %d", len(updates))
	}
}

func TestListShowsFirstReceipt(t *testing.T) {
	store := openStore(t)
	a, _, _ := store.Add(context.Background(), alert("h1", "AWAS", PathCritical))
	_, _, _ = store.Receipt(context.Background(), a.ID, "dev-1", "field-team")

	items, err := store.List(context.Background(), 0, 10)

	if err != nil || len(items) != 1 || items[0].FirstReceiptAt == nil || items[0].Receipts != 1 {
		t.Fatalf("items %+v err %v", items, err)
	}
}

func TestPendingPutsCriticalAlertsBeforeRegularBacklog(t *testing.T) {
	store := openStore(t)
	_, _, _ = store.Add(context.Background(), alert("h1", "SIAGA", PathRegular))
	_, _, _ = store.Add(context.Background(), alert("h2", "AWAS", PathRegular))
	_, _, _ = store.Add(context.Background(), alert("h3", "AWAS", PathCritical))

	pending, _ := store.Pending(context.Background(), "dev-1", now.Add(-time.Hour), 1)

	if len(pending) != 1 || pending[0].HazardID != "h3" {
		t.Fatalf("pending %+v", pending)
	}
}

func TestPendingSkipsAlertsReceivedBeforeTheWindow(t *testing.T) {
	store := openStore(t)
	old := alert("h1", "AWAS", PathRegular)
	old.ReceivedAt = now.Add(-7 * time.Hour)
	_, _, _ = store.Add(context.Background(), old)
	_, _, _ = store.Add(context.Background(), alert("h2", "AWAS", PathRegular))

	pending, err := store.Pending(context.Background(), "dev-1", now.Add(-6*time.Hour), 10)

	if err != nil || len(pending) != 1 || pending[0].HazardID != "h2" {
		t.Fatalf("an old event replayed after a rebuild must not reach the field: %+v err %v", pending, err)
	}
}
