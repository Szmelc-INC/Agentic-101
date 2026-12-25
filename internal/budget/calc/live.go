package calc

import (
	"math"
	"time"
)

// pct turns a 0..1 fraction into a percentage rounded to 0.01.
func pct(f float64) float64 { return math.Round(f*10000) / 100 }

// Reading is one point-in-time view of both windows, as returned by a
// source (a live probe request or the latest statusline snapshot).
// Utilizations are fractions 0..1; resets are absolute times.
type Reading struct {
	Src    string    `json:"src"`    // "live" for the probe, "snapshots" / "snapshots(stale)" otherwise
	At     time.Time `json:"at"`     // when the numbers were measured
	Cached bool      `json:"cached"` // served from the probe cache
	U5     float64   `json:"u5"`
	R5     time.Time `json:"r5"`
	U7     float64   `json:"u7"`
	R7     time.Time `json:"r7"`
}

// Live reports whether the reading came from a live request.
func (r Reading) Live() bool { return len(r.Src) >= 4 && r.Src[:4] == "live" }

// ApplyLive overlays a live reading onto a Status computed from snapshots.
// The current 5h/7d values and resets come from the reading; burn rates are
// kept only when the snapshots describe the same 7d window (their absolute
// level may undercount, their slope is still usable). Projection, pace and
// verdict are recomputed.
func ApplyLive(st Status, r Reading, now time.Time, p Params) Status {
	sameWin := st.HaveData && !st.D7Reset.IsZero() && !st.D7ResetPassed && SameWindow(st.D7Reset.Unix(), r.R7.Unix())
	st.Now = now
	st.HaveData = true
	st.LastTS = r.At
	st.AgeMin = now.Sub(r.At).Minutes()
	st.Stale = now.Sub(r.At) > p.StaleAfter

	st.H5, st.H5Reset, st.H5ResetPassed = pct(r.U5), r.R5, false
	if !r.R5.IsZero() && !now.Before(r.R5) {
		st.H5ResetPassed, st.H5 = true, 0
	}
	st.D7, st.D7Reset, st.D7ResetPassed = pct(r.U7), r.R7, false
	if !now.Before(st.D7Reset) {
		st.D7ResetPassed = true
		for !now.Before(st.D7Reset) {
			st.D7Reset = st.D7Reset.Add(WeekHours * time.Hour)
		}
		st.D7 = 0
		sameWin = false
	}
	st.HoursLeft = st.D7Reset.Sub(now).Hours()
	elapsed := WeekHours - st.HoursLeft

	if !sameWin || len(st.Rates) != 3 {
		st.Rates = nil
		for _, w := range []struct {
			l string
			h float64
		}{{"1h", 1}, {"6h", 6}, {"24h", 24}} {
			st.Rates = append(st.Rates, Rate{Label: w.l, Window: w.h})
		}
	}
	st.CycleRate = 0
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

// ReadingFromStatus turns a snapshot-based Status into a Reading (the
// prototype's `budget now --json` fallback): a missing 5h reset becomes
// now+5h, the 7d reset is now+hours_to_d7_reset.
func ReadingFromStatus(st Status, now time.Time) Reading {
	r := Reading{Src: "snapshots", At: st.LastTS, U5: st.H5 / 100, U7: st.D7 / 100,
		R5: now.Add(5 * time.Hour), R7: now.Add(time.Duration(st.HoursLeft * float64(time.Hour)))}
	if st.Stale {
		r.Src += "(stale)"
	}
	if !st.H5Reset.IsZero() {
		r.R5 = st.H5Reset
	}
	return r
}
