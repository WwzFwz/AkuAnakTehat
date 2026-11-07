// Package cursor keeps the sensor read position in a small file. Losing the file only
// means reading again from the start; downstream dedup absorbs the repeats.
package cursor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// File stores the cursor with write-then-rename, so a crash never leaves half a value.
type File struct{ Path string }

// Load returns an empty cursor when the file does not exist yet.
func (f File) Load() (string, error) {
	data, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(data)), err
}

// Save replaces the stored cursor.
func (f File) Save(cursor string) error {
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return err
	}
	temp := f.Path + ".tmp"
	if err := os.WriteFile(temp, []byte(cursor), 0o600); err != nil {
		return err
	}
	return os.Rename(temp, f.Path)
}
