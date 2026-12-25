// Package source provides the usage readings claude-budget works from.
//
// Two sources exist:
//   - probe: one tiny live request (`claude -p ok --model haiku ...`) whose
//     stream-json output carries a rate_limit_event with both windows. It is
//     the accurate one and is cached for a few minutes.
//   - snapshots: the statusline hook's snapshots.jsonl. Free, but it only
//     moves while a Claude Code UI is open and lags behind (it has been seen
//     at 8%/0% while the live numbers were 19%/48%).
//
// "auto" uses the probe and falls back to snapshots when it fails.
//
// There is intentionally NO OAuth/usage-endpoint source: it would need the
// Claude Code credentials file, which this tool must never read.
package source

import (
	"context"
	"fmt"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
)

// Names of the selectable sources.
const (
	Auto      = "auto"
	Probe     = "probe"
	Snapshots = "snapshots"
)

// Names lists valid --source values (for flags and completion).
var Names = []string{Auto, Probe, Snapshots}

// Source yields the current reading of both windows.
type Source interface {
	Name() string
	// Read returns the reading at now. fresh skips any cache.
	Read(ctx context.Context, now time.Time, fresh bool) (calc.Reading, error)
}

// Func adapts a function to Source.
type Func struct {
	N string
	F func(ctx context.Context, now time.Time, fresh bool) (calc.Reading, error)
}

// Name implements Source.
func (f Func) Name() string { return f.N }

// Read implements Source.
func (f Func) Read(ctx context.Context, now time.Time, fresh bool) (calc.Reading, error) {
	return f.F(ctx, now, fresh)
}

// Fallback tries Primary and, on error, Secondary. Err records why the
// primary failed (nil when it worked).
type Fallback struct {
	Primary, Secondary Source
	Err                error
}

// Name implements Source.
func (f *Fallback) Name() string { return Auto }

// Read implements Source.
func (f *Fallback) Read(ctx context.Context, now time.Time, fresh bool) (calc.Reading, error) {
	r, err := f.Primary.Read(ctx, now, fresh)
	if err == nil {
		f.Err = nil
		return r, nil
	}
	f.Err = err
	r, err2 := f.Secondary.Read(ctx, now, fresh)
	if err2 != nil {
		return r, fmt.Errorf("%s: %v; %s: %w", f.Primary.Name(), err, f.Secondary.Name(), err2)
	}
	return r, nil
}

// Valid reports whether name is a known source.
func Valid(name string) bool {
	for _, n := range Names {
		if n == name {
			return true
		}
	}
	return false
}
