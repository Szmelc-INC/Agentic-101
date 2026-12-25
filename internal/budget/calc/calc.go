// Package calc turns snapshots into budget numbers: burn rates, projection
// at reset, the even-pace line and the lean/ok verdict. Pure functions only.
package calc

import (
	"fmt"
	"math"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/snap"
)

const (
	// WeekHours is the length of the 7-day window.
	WeekHours = 168.0
	// ResetJitter is how far two reset stamps may differ and still name the
	// same window (the API's resets_at drifts by seconds to minutes).
	ResetJitter = int64(3600)
	// DropReset is a pct fall large enough to count as a reset even when the
	// reset stamp did not move.
	DropReset = 20.0
)

// Params tune the verdict.
type Params struct {
	LeanMargin float64       // pct points above the pace line before "lean"
	H5Lean     float64       // 5h pct at or above which to run lean
	StaleAfter time.Duration // snapshot age after which data is "stale"
}

// DefaultParams are the built-in tuning values.
func DefaultParams() Params {
	return Params{LeanMargin: 2, H5Lean: 90, StaleAfter: 20 * time.Minute}
}

// Rate is a burn rate of the 7-day window over a trailing span.
type Rate struct {
	Label  string  `json:"label"`
	Window float64 `json:"window_hours"`
	PerH   float64 `json:"pct_per_hour"`
	Span   float64 `json:"span_hours"` // hours actually covered by samples
	OK     bool    `json:"ok"`
}

// Status is the full picture at one instant.
type Status struct {
	Now      time.Time `json:"now"`
	HaveData bool      `json:"have_data"`
	LastTS   time.Time `json:"last_snapshot"`
	AgeMin   float64   `json:"age_minutes"`
	Stale    bool      `json:"stale"`
	Model    string    `json:"model,omitempty"`
	Source   string    `json:"source,omitempty"` // where the current numbers came from

	H5            float64   `json:"h5_pct"`
	H5Reset       time.Time `json:"h5_reset"`
	H5ResetPassed bool      `json:"h5_reset_passed"`

	D7            float64   `json:"d7_pct"`
	D7Reset       time.Time `json:"d7_reset"`
	D7ResetPassed bool      `json:"d7_reset_passed"` // window rolled over since the last sample: current % unknown
	HoursLeft     float64   `json:"hours_to_d7_reset"`

	Rates      []Rate    `json:"rates"`
	CycleRate  float64   `json:"cycle_avg_pct_per_hour"`
	ProjRate   float64   `json:"projection_pct_per_hour"`
	ProjSource string    `json:"projection_source"`
	Projected  float64   `json:"projected_d7_at_reset"`
	RunsOut    bool      `json:"runs_out_before_reset"`
	RunOutAt   time.Time `json:"run_out_at,omitempty"`

	PaceLine   float64 `json:"pace_line_pct"`    // where an even burn would be right now
	PacePerDay float64 `json:"pace_pct_per_day"` // what may be spent per day from now on
	Lean       bool    `json:"lean"`
	Reason     string  `json:"reason"`
}

// SameWindow reports whether two reset stamps name the same window.
func SameWindow(a, b int64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d <= ResetJitter
}

// CurrentWindow returns the samples belonging to the 7-day window of the
// latest sample, in time order. Samples before a reset (stamp moved forward
// or pct dropped by DropReset) are excluded.
func CurrentWindow(snaps []snap.Snapshot) []snap.Snapshot {
	var d7 []snap.Snapshot
	for _, s := range snaps {
		if s.HasD7() {
			d7 = append(d7, s)
		}
	}
	if len(d7) == 0 {
		return nil
	}
	start := len(d7) - 1
	for start > 0 {
		prev, cur := d7[start-1], d7[start]
		if !SameWindow(*prev.D7Reset, *cur.D7Reset) || *prev.D7-*cur.D7 >= DropReset {
			break
		}
		start--
	}
	return d7[start:]
}

// BurnRate is the average 7d pct/hour over roughly the trailing window
// hours. The base sample is the latest one at or before now-window (or the
// first of the window); it needs at least half the window covered.
func BurnRate(win []snap.Snapshot, now time.Time, label string, window float64) Rate {
	r := Rate{Label: label, Window: window}
	if len(win) < 2 {
		return r
	}
	start := now.Unix() - int64(window*3600)
	base := win[0]
	for _, s := range win {
		if s.TS > start {
			break
		}
		base = s
	}
	end := win[len(win)-1]
	r.Span = float64(end.TS-base.TS) / 3600
	if r.Span < window/2 || r.Span <= 0 {
		return r
	}
	r.PerH = math.Max(0, (*end.D7-*base.D7)/r.Span)
	r.OK = true
	return r
}

// Compute builds the Status for now from all known snapshots.
func Compute(snaps []snap.Snapshot, now time.Time, p Params) Status {
	st := Status{Now: now}
	var last *snap.Snapshot
	for i := len(snaps) - 1; i >= 0; i-- {
		if snaps[i].HasD7() || snaps[i].HasH5() {
			last = &snaps[i]
			break
		}
	}
	if last == nil {
		st.Reason = "no snapshots yet: open Claude Code so the statusline hook can record usage"
		return st
	}
	st.HaveData = true
	st.LastTS = time.Unix(last.TS, 0)
	st.AgeMin = now.Sub(st.LastTS).Minutes()
	st.Stale = now.Sub(st.LastTS) > p.StaleAfter
	st.Model = last.Model

	if last.HasH5() {
		st.H5 = *last.H5
		st.H5Reset = time.Unix(*last.H5Reset, 0)
		if !now.Before(st.H5Reset) {
			st.H5ResetPassed = true
			st.H5 = 0
		}
	}

	win := CurrentWindow(snaps)
	if len(win) == 0 {
		st.Reason = "no 7-day data in snapshots"
		return st
	}
	cur := win[len(win)-1]
	st.D7 = *cur.D7
	st.D7Reset = time.Unix(*cur.D7Reset, 0)
	if !now.Before(st.D7Reset) {
		// The window rolled over after the last sample: usage restarted
		// near 0 but nothing has been measured yet. Plan on the next window.
		st.D7ResetPassed = true
		for !now.Before(st.D7Reset) {
			st.D7Reset = st.D7Reset.Add(WeekHours * time.Hour)
		}
		st.D7 = 0
		win = nil
	}
	st.HoursLeft = st.D7Reset.Sub(now).Hours()
	elapsed := WeekHours - st.HoursLeft

	for _, w := range []struct {
		l string
		h float64
	}{{"1h", 1}, {"6h", 6}, {"24h", 24}} {
		st.Rates = append(st.Rates, BurnRate(win, now, w.l, w.h))
	}
	if elapsed >= 1 && !st.D7ResetPassed {
		st.CycleRate = st.D7 / elapsed
	}

	st.ProjRate, st.ProjSource = st.CycleRate, "cycle average"
	if r := st.Rates[2]; r.OK {
		st.ProjRate, st.ProjSource = r.PerH, "24h rate"
	}
	st.Projected, st.RunsOut, st.RunOutAt = Project(st.D7, st.ProjRate, st.HoursLeft, now)

	st.PaceLine = PaceLine(elapsed)
	st.PacePerDay = PacePerDay(st.D7, st.HoursLeft)
	st.Lean, st.Reason = Verdict(st, p)
	return st
}

// Project returns the 7d pct expected at reset at rate pct/h, whether it
// crosses 100 before the reset, and when.
func Project(used, rate, hoursLeft float64, now time.Time) (float64, bool, time.Time) {
	proj := used + rate*hoursLeft
	if used >= 100 {
		return proj, true, now
	}
	if proj < 100 || rate <= 0 {
		return proj, false, time.Time{}
	}
	h := (100 - used) / rate
	return proj, true, now.Add(time.Duration(h * float64(time.Hour)))
}

// PaceLine is the pct an even burn would have used after elapsed hours.
func PaceLine(elapsed float64) float64 {
	return clamp(elapsed/WeekHours*100, 0, 100)
}

// PacePerDay is how many pct per day may be spent from now to land on 100
// exactly at reset.
func PacePerDay(used, hoursLeft float64) float64 {
	if hoursLeft <= 0 {
		return 0
	}
	return math.Max(0, 100-used) / (hoursLeft / 24)
}

// Verdict decides whether to run lean and says why in one phrase.
func Verdict(st Status, p Params) (bool, string) {
	switch {
	case st.D7ResetPassed:
		return false, "7d window just reset: fresh budget"
	case st.D7 >= 100:
		return true, "7d limit exhausted"
	case st.RunsOut:
		return true, fmt.Sprintf("projected %.0f%% at reset: runs out %s early", st.Projected, Dur(st.D7Reset.Sub(st.RunOutAt)))
	case st.D7 > st.PaceLine+p.LeanMargin:
		return true, fmt.Sprintf("7d %.0f%% is %.0f pts above the pace line (%.0f%%)", st.D7, st.D7-st.PaceLine, st.PaceLine)
	case !st.H5ResetPassed && st.H5 >= p.H5Lean:
		return true, fmt.Sprintf("5h window at %.0f%%", st.H5)
	}
	return false, fmt.Sprintf("7d %.0f%% vs pace line %.0f%%: on track", st.D7, st.PaceLine)
}

// Dur renders a duration compactly: 1d5h, 3h12m, 7m.
func Dur(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	m := int(d.Round(time.Minute).Minutes())
	days, hours, mins := m/1440, m%1440/60, m%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd%dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh%02dm", hours, mins)
	}
	return fmt.Sprintf("%dm", mins)
}

func clamp(v, lo, hi float64) float64 { return math.Min(hi, math.Max(lo, v)) }
