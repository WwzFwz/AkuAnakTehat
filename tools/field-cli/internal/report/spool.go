package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Spool keeps one JSON file per report in a directory, so a report survives a
// crash or a lost connection and is resent later with the same report_id.
type Spool struct {
	dir string
}

type entry struct {
	Report   Report `json:"report"`
	Accepted bool   `json:"accepted"`
}

// OpenSpool creates the directory when it does not exist yet.
func OpenSpool(dir string) (*Spool, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("spool directory is empty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating spool: %w", err)
	}
	return &Spool{dir: dir}, nil
}

// Save stores a validated report as pending.
func (s *Spool) Save(r Report) error {
	if err := r.Validate(); err != nil {
		return err
	}
	return s.write(entry{Report: r})
}

// MarkAccepted records that Client API answered 202 for this report.
func (s *Spool) MarkAccepted(reportID string) error {
	e, err := s.read(s.path(reportID))
	if err != nil {
		return err
	}
	e.Accepted = true
	return s.write(e)
}

// Pending returns the reports not yet accepted, oldest report_id file first.
func (s *Spool) Pending() ([]Report, error) {
	files, err := filepath.Glob(filepath.Join(s.dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	pending := []Report{}
	for _, file := range files {
		e, err := s.read(file)
		if err != nil {
			return nil, err
		}
		if !e.Accepted {
			pending = append(pending, e.Report)
		}
	}
	return pending, nil
}

func (s *Spool) path(reportID string) string { return filepath.Join(s.dir, reportID+".json") }

func (s *Spool) read(file string) (entry, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return entry{}, fmt.Errorf("reading spooled report: %w", err)
	}
	var e entry
	if err := json.Unmarshal(raw, &e); err != nil {
		return entry{}, fmt.Errorf("spooled report %s is damaged: %w", filepath.Base(file), err)
	}
	return e, nil
}

// write replaces the file through a rename, so a crash never leaves half a report.
func (s *Spool) write(e entry) error {
	raw, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	target := s.path(e.Report.ReportID)
	temp := target + ".tmp"
	if err := os.WriteFile(temp, raw, 0o600); err != nil {
		return fmt.Errorf("writing spooled report: %w", err)
	}
	return os.Rename(temp, target)
}
