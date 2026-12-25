package backup

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// PruneOptions select what Prune removes: the newest Keep backups always
// stay; of the rest, those older than OlderThan go (all of them when
// OlderThan is 0). The newest backup is never removed.
type PruneOptions struct {
	Keep      int
	OlderThan time.Duration
	DryRun    bool
	Now       func() time.Time
}

// Prune removes backups per o and returns them. The index is rewritten
// first, then the archives are deleted, so a crash leaves at worst an
// orphan file, never an index entry without its archive.
func Prune(o PruneOptions) ([]Entry, error) {
	if o.Keep < 0 || o.OlderThan < 0 {
		return nil, errors.New("--keep and --older-than must not be negative")
	}
	if o.Keep == 0 && o.OlderThan == 0 {
		return nil, errors.New("nothing to prune by: give --keep N and/or --older-than D")
	}
	now := time.Now()
	if o.Now != nil {
		now = o.Now()
	}
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	ix, err := loadIndex(dir)
	if err != nil {
		return nil, err
	}
	sortEntries(ix.Backups)
	var gone, kept []Entry
	for i, e := range ix.Backups {
		if i >= max(o.Keep, 1) && (o.OlderThan == 0 || now.Sub(e.Time) > o.OlderThan) {
			gone = append(gone, e)
		} else {
			kept = append(kept, e)
		}
	}
	if gone == nil {
		gone = []Entry{}
	}
	if o.DryRun || len(gone) == 0 {
		return gone, nil
	}
	ix.Backups = kept
	if err := saveIndex(dir, ix); err != nil {
		return nil, err
	}
	for _, e := range gone {
		p, err := archivePath(dir, e)
		if err != nil {
			continue // never delete a path the index does not safely name
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return gone, err
		}
	}
	return gone, nil
}

// ParseAge parses a retention age: Go durations (36h, 90m) plus d (days)
// and w (weeks), e.g. 30d, 2w, 1w3d.
func ParseAge(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "0" {
		return 0, nil
	}
	var total time.Duration
	rest := s
	for rest != "" {
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i == 0 || i == len(rest) {
			break
		}
		unit := rest[i]
		if unit != 'd' && unit != 'w' {
			break
		}
		n, err := strconv.Atoi(rest[:i])
		if err != nil {
			return 0, fmt.Errorf("invalid age %q", s)
		}
		d := time.Duration(n) * 24 * time.Hour
		if unit == 'w' {
			d *= 7
		}
		total += d
		rest = rest[i+1:]
	}
	if rest != "" {
		d, err := time.ParseDuration(rest)
		if err != nil {
			return 0, fmt.Errorf("invalid age %q (use e.g. 30d, 2w, 36h)", s)
		}
		total += d
	}
	if total < 0 {
		return 0, fmt.Errorf("invalid age %q: negative", s)
	}
	return total, nil
}
