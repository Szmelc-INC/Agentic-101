package calc

import (
	"math"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/snap"
)

const t0 = int64(1_800_000_000)

func s(ts int64, d7 float64, reset int64) snap.Snapshot {
	return snap.Snapshot{TS: ts, D7: snap.F(d7), D7Reset: snap.I(reset), H5: snap.F(10), H5Reset: snap.I(ts + 3600)}
}

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

func TestPaceMath(t *testing.T) {
	near(t, "PaceLine(84h)", PaceLine(84), 50)
	near(t, "PaceLine(200h)", PaceLine(200), 100)
	near(t, "PacePerDay(90, 24h)", PacePerDay(90, 24), 10)
	near(t, "PacePerDay(40, 72h)", PacePerDay(40, 72), 20)
	near(t, "PacePerDay(120, 24h)", PacePerDay(120, 24), 0)
	near(t, "PacePerDay(50, 0h)", PacePerDay(50, 0), 0)
}

func TestProject(t *testing.T) {
	now := time.Unix(t0, 0)
	p, out, at := Project(80, 1, 10, now)
	near(t, "proj", p, 90)
	if out || !at.IsZero() {
		t.Fatalf("80+1*10 should not run out")
	}
	p, out, at = Project(90, 2, 10, now)
	near(t, "proj", p, 110)
	if !out || at.Sub(now) != 5*time.Hour {
		t.Fatalf("90+2/h runs out in 5h, got %v %v", out, at.Sub(now))
	}
	if _, out, _ := Project(100, 0, 10, now); !out {
		t.Fatal("100% is out")
	}
}

func TestCurrentWindowSplitsOnReset(t *testing.T) {
	r1, r2 := t0+3600, t0+3600+168*3600
	snaps := []snap.Snapshot{
		s(t0-7200, 95, r1),
		s(t0-3600, 97, r1+30), // jitter: same window
		s(t0+4000, 2, r2),     // new window
		s(t0+5000, 3, r2-120),
	}
	w := CurrentWindow(snaps)
	if len(w) != 2 || *w[0].D7 != 2 {
		t.Fatalf("want 2 samples of the new window, got %d", len(w))
	}
	// Same stamp but a big pct drop also splits.
	drop := []snap.Snapshot{s(t0, 80, r1), s(t0+60, 5, r1)}
	if w := CurrentWindow(drop); len(w) != 1 {
		t.Fatalf("pct drop should split, got %d", len(w))
	}
	if w := CurrentWindow(snaps[:2]); len(w) != 2 {
		t.Fatalf("jitter should not split, got %d", len(w))
	}
}

func TestBurnRate(t *testing.T) {
	reset := t0 + 100*3600
	var snaps []snap.Snapshot
	// 1 pct/hour for 30 hours, one sample per 10 min.
	for m := int64(0); m <= 30*60; m += 10 {
		snaps = append(snaps, s(t0+m*60, 20+float64(m)/60, reset))
	}
	now := time.Unix(t0+30*3600, 0)
	for _, w := range []float64{1, 6, 24} {
		r := BurnRate(snaps, now, "x", w)
		if !r.OK {
			t.Fatalf("%vh rate not ok", w)
		}
		near(t, "rate", r.PerH, 1)
	}
	// Only 2h of data: 24h rate must not pretend.
	if r := BurnRate(snaps[len(snaps)-13:], now, "24h", 24); r.OK {
		t.Fatalf("24h rate from 2h of data: %+v", r)
	}
	if r := BurnRate(snaps[:1], now, "1h", 1); r.OK {
		t.Fatal("one sample is no rate")
	}
}

func TestComputeRunsOutAndLean(t *testing.T) {
	now := time.Unix(t0, 0)
	reset := t0 + 30*3600 // 30h left => 138h elapsed, pace line 82.1%
	var snaps []snap.Snapshot
	for h := int64(24); h >= 0; h-- {
		snaps = append(snaps, s(t0-h*3600, 90-float64(h)*0.5, reset)) // 0.5 %/h
	}
	st := Compute(snaps, now, DefaultParams())
	if !st.HaveData || st.Stale {
		t.Fatalf("have=%v stale=%v", st.HaveData, st.Stale)
	}
	near(t, "D7", st.D7, 90)
	near(t, "HoursLeft", st.HoursLeft, 30)
	near(t, "ProjRate", st.ProjRate, 0.5)
	if st.ProjSource != "24h rate" {
		t.Fatalf("source %q", st.ProjSource)
	}
	near(t, "Projected", st.Projected, 105)
	if !st.RunsOut || st.RunOutAt.Sub(now) != 20*time.Hour {
		t.Fatalf("runs out in 20h expected, got %v %v", st.RunsOut, st.RunOutAt.Sub(now))
	}
	near(t, "PacePerDay", st.PacePerDay, 8)
	if !st.Lean {
		t.Fatal("should be lean")
	}
}

func TestComputeOnTrackAndCycleFallback(t *testing.T) {
	now := time.Unix(t0, 0)
	reset := t0 + 84*3600 // half-way
	st := Compute([]snap.Snapshot{s(t0-60, 40, reset)}, now, DefaultParams())
	if st.ProjSource != "cycle average" {
		t.Fatalf("source %q", st.ProjSource)
	}
	near(t, "CycleRate", st.CycleRate, 40.0/84)
	near(t, "Projected", st.Projected, 80)
	if st.RunsOut || st.Lean {
		t.Fatalf("40%% at half-way is on track: %+v", st)
	}
}

func TestComputeResetPassedAndEmpty(t *testing.T) {
	now := time.Unix(t0, 0)
	st := Compute([]snap.Snapshot{s(t0-7200, 97, t0-3600)}, now, DefaultParams())
	if !st.D7ResetPassed || st.D7 != 0 || st.Lean || !st.Stale {
		t.Fatalf("reset passed: %+v", st)
	}
	if got := st.D7Reset.Unix(); got != t0-3600+168*3600 {
		t.Fatalf("next reset %d", got)
	}
	if st := Compute(nil, now, DefaultParams()); st.HaveData {
		t.Fatal("empty must have no data")
	}
}

func TestDur(t *testing.T) {
	for d, want := range map[time.Duration]string{
		29*time.Hour + 20*time.Minute: "1d5h",
		3*time.Hour + 7*time.Minute:   "3h07m",
		7 * time.Minute:               "7m",
	} {
		if got := Dur(d); got != want {
			t.Errorf("Dur(%v) = %q, want %q", d, got, want)
		}
	}
}
