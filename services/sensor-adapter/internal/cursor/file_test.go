package cursor

import (
	"path/filepath"
	"testing"
)

func TestLoadOfMissingFileIsEmpty(t *testing.T) {
	store := File{Path: filepath.Join(t.TempDir(), "cursor")}

	value, err := store.Load()

	if err != nil || value != "" {
		t.Fatalf("value %q err %v", value, err)
	}
}

func TestSaveThenLoadReturnsCursor(t *testing.T) {
	store := File{Path: filepath.Join(t.TempDir(), "nested", "cursor")}
	_ = store.Save("eyJvIjo0Mn0")

	value, err := store.Load()

	if err != nil || value != "eyJvIjo0Mn0" {
		t.Fatalf("value %q err %v", value, err)
	}
}
