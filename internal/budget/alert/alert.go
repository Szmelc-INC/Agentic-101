// Package alert decides which watch notifications to send and remembers
// which ones were already sent, so no alert ever repeats within a window.
package alert

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
)

// State is persisted between watch runs.
type State struct {
	Window    int64           `json:"window"`              // 7d reset epoch of the tracked window (0 = none yet)
	Estimated bool            `json:"estimated,omitempty"` // Window was extrapolated (+168h), not measured
	Fired     map[string]bool `json:"fired"`
	LastCheck int64           `json:"last_check"`
}

// Alert is one notification to send.
type Alert struct {
	ID       string      `json:"id"`
	Title    string      `json:"title"`
	Desc     string      `json:"desc"`
	Severity string      `json:"severity"` // ok | warn | fail
	Ping     bool        `json:"ping"`
	Fields   [][2]string `json:"fields,omitempty"`
	Marks    []string    `json:"-"` // Fired keys to set once sent
}

// Rules tune Evaluate.
type Rules struct {
	Thresholds []float64 // 7d pct steps, e.g. 50 75 90
	PingFrom   float64   // threshold at or above which to ping
}

// DefaultRules are the built-in thresholds.
func DefaultRules() Rules { return Rules{Thresholds: []float64{50, 75, 90}, PingFrom: 90} }

// Evaluate compares the status with the previous state. It returns the alerts
// due now and the next state WITHOUT their marks; call Mark for every alert
// actually delivered (a failed send then retries next run).
func Evaluate(st calc.Status, prev State, r Rules) ([]Alert, State) {
	next := State{Window: prev.Window, Estimated: prev.Estimated, Fired: map[string]bool{}, LastCheck: st.Now.Unix()}
	for k, v := range prev.Fired {
		next.Fired[k] = v
	}
	if !st.HaveData || st.D7Reset.IsZero() {
		return nil, next
	}
	var out []Alert
	now := st.Now.Unix()
	dataWin := st.D7Reset.Unix()

	switch {
	case prev.Window == 0:
		// First run: adopt the window, no reset news.
		next.Window, next.Estimated = dataWin, st.D7ResetPassed
	case now >= prev.Window:
		// Wall clock passed the tracked reset.
		out = append(out, resetAlert(st, prev.Window))
		next = State{Window: dataWin, Estimated: st.D7ResetPassed, Fired: map[string]bool{}, LastCheck: now}
	case !calc.SameWindow(dataWin, prev.Window):
		if prev.Estimated || dataWin < prev.Window {
			// Measured stamp replaces our guess (or an early-reset glitch): adopt silently.
			next.Window, next.Estimated = dataWin, st.D7ResetPassed
		} else {
			// Data shows a later window than tracked: it reset early.
			out = append(out, resetAlert(st, prev.Window))
			next = State{Window: dataWin, Estimated: st.D7ResetPassed, Fired: map[string]bool{}, LastCheck: now}
		}
	default:
		if prev.Estimated && !st.D7ResetPassed {
			next.Window, next.Estimated = dataWin, false
		}
	}

	if st.D7ResetPassed {
		return out, next // current pct unknown: no threshold/projection alerts
	}

	ths := append([]float64(nil), r.Thresholds...)
	sort.Float64s(ths)
	var crossed []string
	top := -1.0
	for _, t := range ths {
		if st.D7 >= t {
			crossed = append(crossed, key(t))
			if !next.Fired[key(t)] {
				top = t
			}
		}
	}
	if top >= 0 {
		sev := "warn"
		if top >= r.PingFrom {
			sev = "fail"
		}
		out = append(out, Alert{
			ID:       key(top),
			Title:    fmt.Sprintf("Claude 7d budget crossed %.0f%%", top),
			Desc:     fmt.Sprintf("Weekly usage is at **%.0f%%**, resets in %s. Pace from here: **%.1f%%/day**.", st.D7, calc.Dur(st.D7Reset.Sub(st.Now)), st.PacePerDay),
			Severity: sev,
			Ping:     top >= r.PingFrom,
			Fields:   fields(st),
			Marks:    crossed, // jumping 40->80 fires 75 only and retires 50 too
		})
	}

	if st.RunsOut && !next.Fired["runout"] {
		out = append(out, Alert{
			ID:       "runout",
			Title:    "Claude 7d budget runs out before reset",
			Desc:     fmt.Sprintf("At %.2f%%/h (%s) the weekly limit hits 100%% around **%s**, %s before the reset. Run lean: %.1f%%/day max.", st.ProjRate, st.ProjSource, st.RunOutAt.Local().Format("Mon 15:04"), calc.Dur(st.D7Reset.Sub(st.RunOutAt)), st.PacePerDay),
			Severity: "fail",
			Ping:     true,
			Fields:   fields(st),
			Marks:    []string{"runout"},
		})
	}
	return out, next
}

// Mark records a delivered alert in s.
func (s *State) Mark(a Alert) {
	if s.Fired == nil {
		s.Fired = map[string]bool{}
	}
	for _, k := range a.Marks {
		s.Fired[k] = true
	}
}

func resetAlert(st calc.Status, old int64) Alert {
	return Alert{
		ID:       "reset",
		Title:    "Claude 7d budget reset",
		Desc:     fmt.Sprintf("Fresh weekly budget since %s. Even pace: **%.1f%%/day**.", time.Unix(old, 0).Local().Format("Mon 15:04"), 100/7.0),
		Severity: "ok",
		Fields:   [][2]string{{"next reset", st.D7Reset.Local().Format("Mon Jan 2 15:04")}},
	}
}

func fields(st calc.Status) [][2]string {
	return [][2]string{
		{"7d", fmt.Sprintf("%.0f%%", st.D7)},
		{"5h", fmt.Sprintf("%.0f%%", st.H5)},
		{"projected", fmt.Sprintf("%.0f%%", st.Projected)},
		{"reset in", calc.Dur(st.D7Reset.Sub(st.Now))},
	}
}

func key(t float64) string { return fmt.Sprintf("d7-%.0f", t) }

// Load reads state from path; a missing file yields the zero state.
func Load(path string) (State, error) {
	var s State
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return State{Fired: map[string]bool{}}, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("%s: %w", path, err)
	}
	if s.Fired == nil {
		s.Fired = map[string]bool{}
	}
	return s, nil
}

// Save writes state atomically (temp file + rename).
func Save(path string, s State) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".watch-state-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}
