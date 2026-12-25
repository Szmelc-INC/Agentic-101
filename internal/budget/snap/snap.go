// Package snap reads the usage snapshots written by the statusline hook
// (hook/budget_hook.py) to snapshots.jsonl.
package snap

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sort"
)

// Snapshot is one throttled sample of the Claude Code statusline payload.
// Percentages are 0..100; reset times are absolute UTC epoch seconds.
type Snapshot struct {
	TS      int64    `json:"ts"`
	H5      *float64 `json:"h5"`
	H5Reset *int64   `json:"h5_reset"`
	D7      *float64 `json:"d7"`
	D7Reset *int64   `json:"d7_reset"`
	Model   string   `json:"model,omitempty"`
	Session string   `json:"session,omitempty"`
}

// HasD7 reports whether the sample carries a usable 7-day window.
func (s Snapshot) HasD7() bool { return s.D7 != nil && s.D7Reset != nil }

// HasH5 reports whether the sample carries a usable 5-hour window.
func (s Snapshot) HasH5() bool { return s.H5 != nil && s.H5Reset != nil }

// Load reads every snapshot with TS >= since from path, sorted by time.
// A missing file is not an error (empty result). Malformed lines are skipped.
func Load(path string, since int64) ([]Snapshot, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Parse(f, since)
}

// Parse decodes JSONL snapshots from r (see Load).
func Parse(r io.Reader, since int64) ([]Snapshot, error) {
	var out []Snapshot
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var s Snapshot
		if json.Unmarshal(line, &s) != nil || s.TS < since {
			continue
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out, sc.Err()
}

// F and I are pointer helpers for tests and fixtures.
func F(v float64) *float64 { return &v }
func I(v int64) *int64     { return &v }
