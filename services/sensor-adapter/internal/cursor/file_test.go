package cursor

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadOfMissingFileIsEmpty(t *testing.T) {
	store := File{Path: filepath.Join(t.TempDir(), "cursor")}

	position, err := store.Load()

	if err != nil || position != (Position{}) {
		t.Fatalf("position %+v err %v", position, err)
	}
}

func TestSaveThenLoadReturnsCursorAndClock(t *testing.T) {
	store := File{Path: filepath.Join(t.TempDir(), "nested", "cursor")}
	at := time.Date(2026, 11, 12, 1, 15, 56, 0, time.UTC)
	_ = store.Save(Position{Cursor: "eyJvIjo0Mn0", GeneratedAt: at})

	position, err := store.Load()

	if err != nil || position.Cursor != "eyJvIjo0Mn0" || !position.GeneratedAt.Equal(at) {
		t.Fatalf("position %+v err %v", position, err)
	}
}

func TestFileWithOnlyACursorStillLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cursor")
	_ = os.WriteFile(path, []byte("eyJvIjozMzE0fQ"), 0o600)

	position, err := File{Path: path}.Load()

	if err != nil || position.Cursor != "eyJvIjozMzE0fQ" || !position.GeneratedAt.IsZero() {
		t.Fatalf("position %+v err %v", position, err)
	}
}
