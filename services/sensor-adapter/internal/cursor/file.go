// Package cursor keeps the sensor read position in a small file. Losing the file only
// means reading again from the start; downstream dedup absorbs the repeats.
package cursor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"example.com/akuanaktehat/sensor-adapter/internal/poller"
)

// Position is the poller's read position.
type Position = poller.Position

// File stores the position with write-then-rename, so a crash never leaves half a
// value. The first line is the cursor and the second, when present, the clock; a
// file written before the clock was kept has only the cursor.
type File struct{ Path string }

// Load returns an empty position when the file does not exist yet.
func (f File) Load() (Position, error) {
	data, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return Position{}, nil
	}
	if err != nil {
		return Position{}, err
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	position := Position{Cursor: strings.TrimSpace(lines[0])}
	if len(lines) > 1 {
		if at, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(lines[1])); parseErr == nil {
			position.GeneratedAt = at.UTC()
		}
	}
	return position, nil
}

// Save replaces the stored position.
func (f File) Save(position Position) error {
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return err
	}
	content := position.Cursor
	if !position.GeneratedAt.IsZero() {
		content += "\n" + position.GeneratedAt.UTC().Format(time.RFC3339Nano)
	}
	temp := f.Path + ".tmp"
	if err := os.WriteFile(temp, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Rename(temp, f.Path)
}
