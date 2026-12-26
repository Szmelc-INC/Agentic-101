// Package army is the ARMY dashboard core: the on-disk ledger of the last
// known provider limits, the task queue derived from session boards, and
// per-provider health.
package army

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

// Documenter is implemented by providers that ship a built-in table of
// documented limits (Origin documented).
type Documenter interface{ Documented() []provider.Window }

// Described is implemented by providers that know their kind and key env vars.
type Described interface {
	Kind() string
	KeyEnv() []string
}

// DataDir is $XDG_DATA_HOME/agentic (default ~/.local/share/agentic).
func DataDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "agentic")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".local", "share", "agentic")
}

// LedgerPath is <data>/ledger.json.
func LedgerPath() string { return filepath.Join(DataDir(), "ledger.json") }

// Entry is what is known about one provider.
type Entry struct {
	Status     provider.Status   `json:"status"`               // last probe
	Measured   []provider.Window `json:"measured,omitempty"`   // last windows with a measured origin
	MeasuredAt time.Time         `json:"measured_at,omitzero"` // when Measured was read
	LastError  string            `json:"last_error,omitempty"` // last non-empty error
	ErrorAt    time.Time         `json:"error_at,omitzero"`
	UpdatedAt  time.Time         `json:"updated_at"`
}

// Ledger maps provider name to Entry.
type Ledger struct {
	Version   int              `json:"version"`
	Providers map[string]Entry `json:"providers"`
}

// Store is a ledger file.
type Store struct {
	Path string           // "" = LedgerPath()
	Now  func() time.Time // nil = time.Now
}

func (s Store) path() string {
	if s.Path != "" {
		return s.Path
	}
	return LedgerPath()
}

func (s Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Load reads the ledger; a missing file is an empty ledger.
func (s Store) Load() (Ledger, error) {
	l := Ledger{Version: 1, Providers: map[string]Entry{}}
	b, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return l, err
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return Ledger{Version: 1, Providers: map[string]Entry{}}, err
	}
	if l.Providers == nil {
		l.Providers = map[string]Entry{}
	}
	return l, nil
}

// Update merges fresh statuses into the ledger and writes it atomically (temp
// file in the same directory, then rename). Per provider: Status is replaced;
// Measured is replaced only when the new status has measured windows;
// LastError is replaced only when the new status has an error. A corrupt
// ledger is moved to ledger.json.bad and rebuilt, never silently dropped.
func (s Store) Update(sts []provider.Status) (Ledger, error) {
	l, err := s.Load()
	if err != nil {
		_ = os.Rename(s.path(), s.path()+".bad")
		l = Ledger{Version: 1, Providers: map[string]Entry{}}
	}
	now := s.now()
	for _, st := range sts {
		if st.Provider == "" {
			continue
		}
		if st.At.IsZero() {
			st.At = now
		}
		e := l.Providers[st.Provider]
		e.Status = st
		e.UpdatedAt = now
		if m := measured(st.Windows); len(m) > 0 {
			e.Measured, e.MeasuredAt = m, st.At
		}
		if st.Err != "" {
			e.LastError, e.ErrorAt = st.Err, st.At
		}
		l.Providers[st.Provider] = e
	}
	l.Version = 1
	return l, s.write(l)
}

func measured(ws []provider.Window) []provider.Window {
	var out []provider.Window
	for _, w := range ws {
		if w.Origin == provider.OriginMeasured || w.Origin == provider.OriginEstimated {
			out = append(out, w)
		}
	}
	return out
}

func (s Store) write(l Ledger) error {
	dir := filepath.Dir(s.path())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".ledger-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.path()); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Names lists ledger providers, sorted.
func (l Ledger) Names() []string {
	out := make([]string, 0, len(l.Providers))
	for n := range l.Providers {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// LastError is the most recent error across providers.
type LastError struct {
	Provider string    `json:"provider"`
	Error    string    `json:"error"`
	At       time.Time `json:"at"`
}

// LastError returns the newest recorded error (zero value = none).
func (l Ledger) LastError() LastError {
	var best LastError
	for n, e := range l.Providers {
		if e.LastError != "" && (e.ErrorAt.After(best.At) || best.Provider == "") {
			best = LastError{Provider: n, Error: e.LastError, At: e.ErrorAt}
		}
	}
	return best
}

// Health is one provider's health line.
type Health struct {
	Provider  string    `json:"provider"`
	Kind      string    `json:"kind"`
	State     string    `json:"state"`
	Summary   string    `json:"summary,omitempty"`
	LastError string    `json:"last_error,omitempty"`
	ErrorAt   time.Time `json:"error_at,omitzero"`
	CheckedAt time.Time `json:"checked_at,omitzero"`
	AgeSec    int64     `json:"age_sec"` // ledger age; -1 = never probed
}

// Health lists per-provider state, last error and ledger age at now. Providers
// in names but not in the ledger appear as unknown with age -1.
func (l Ledger) Health(now time.Time, names ...string) []Health {
	seen := map[string]bool{}
	var out []Health
	add := func(n string) {
		if seen[n] {
			return
		}
		seen[n] = true
		e, ok := l.Providers[n]
		if !ok {
			out = append(out, Health{Provider: n, State: provider.StateUnknown, AgeSec: -1})
			return
		}
		out = append(out, Health{Provider: n, Kind: e.Status.Kind, State: e.Status.State, Summary: e.Status.Summary,
			LastError: e.LastError, ErrorAt: e.ErrorAt, CheckedAt: e.Status.At, AgeSec: int64(now.Sub(e.UpdatedAt).Seconds())})
	}
	for _, n := range names {
		add(n)
	}
	for _, n := range l.Names() {
		add(n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Provider < out[j].Provider })
	return out
}
