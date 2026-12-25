package alert

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
)

const t0 = int64(1_800_000_000)

func status(now, reset int64, d7 float64, runsOut bool) calc.Status {
	return calc.Status{
		Now: time.Unix(now, 0), HaveData: true, D7: d7, D7Reset: time.Unix(reset, 0),
		RunsOut: runsOut, RunOutAt: time.Unix(now+3600, 0), Projected: 120,
	}
}

// run evaluates and marks every alert as delivered.
func run(st calc.Status, prev State) ([]Alert, State) {
	as, next := Evaluate(st, prev, DefaultRules())
	for _, a := range as {
		next.Mark(a)
	}
	return as, next
}

func ids(as []Alert) []string {
	var out []string
	for _, a := range as {
		out = append(out, a.ID)
	}
	return out
}

func TestThresholdsFireOnceAndSkip(t *testing.T) {
	reset := t0 + 100*3600
	as, st := run(status(t0, reset, 40, false), State{})
	if len(as) != 0 || st.Window != reset {
		t.Fatalf("40%%: %v %+v", ids(as), st)
	}
	as, st = run(status(t0+900, reset, 52, false), st)
	if len(as) != 1 || as[0].ID != "d7-50" || as[0].Severity != "warn" || as[0].Ping {
		t.Fatalf("52%%: %+v", as)
	}
	if as, _ := run(status(t0+1800, reset+40, 60, false), st); len(as) != 0 {
		t.Fatalf("repeat at 60%% (with reset jitter): %v", ids(as))
	}
	// Jump straight past 75 and 90: only the top one fires, and pings.
	as, st = run(status(t0+2700, reset, 91, false), st)
	if len(as) != 1 || as[0].ID != "d7-90" || !as[0].Ping || as[0].Severity != "fail" {
		t.Fatalf("91%%: %+v", as)
	}
	if !st.Fired["d7-75"] {
		t.Fatal("75 should be retired by the 90 jump")
	}
	if as, _ := run(status(t0+3600, reset, 95, false), st); len(as) != 0 {
		t.Fatalf("repeat at 95%%: %v", ids(as))
	}
}

func TestRunOutOncePerWindow(t *testing.T) {
	reset := t0 + 30*3600
	_, st := run(status(t0, reset, 10, false), State{})
	as, st := run(status(t0+900, reset, 20, true), st)
	if len(as) != 1 || as[0].ID != "runout" || !as[0].Ping || as[0].Severity != "fail" {
		t.Fatalf("runout: %+v", as)
	}
	if as, _ := run(status(t0+1800, reset, 21, true), st); len(as) != 0 {
		t.Fatalf("runout repeated: %v", ids(as))
	}
}

func TestResetFiresAndRearms(t *testing.T) {
	reset := t0 + 3600
	_, st := run(status(t0, reset, 92, true), State{})
	if !st.Fired["d7-90"] || !st.Fired["runout"] {
		t.Fatalf("setup: %+v", st)
	}
	// Timer runs after the reset, but data is stale (old window, reset passed).
	next := reset + 168*3600
	stale := status(reset+600, next, 0, false)
	stale.D7ResetPassed = true
	as, st := run(stale, st)
	if len(as) != 1 || as[0].ID != "reset" || as[0].Severity != "ok" || as[0].Ping {
		t.Fatalf("reset: %+v", as)
	}
	if len(st.Fired) != 0 || !st.Estimated || st.Window != next {
		t.Fatalf("state after reset: %+v", st)
	}
	// Fresh data arrives with a slightly different stamp: no second reset alert.
	as, st = run(status(reset+1200, next+90*60, 1, false), st)
	if len(as) != 0 || st.Estimated || st.Window != next+90*60 {
		t.Fatalf("adopt measured window: %v %+v", ids(as), st)
	}
	// Thresholds are armed again.
	if as, _ := run(status(reset+5000, next+90*60, 55, false), st); len(as) != 1 || as[0].ID != "d7-50" {
		t.Fatalf("re-armed: %v", ids(as))
	}
}

func TestEarlyResetFromData(t *testing.T) {
	reset := t0 + 50*3600
	_, st := run(status(t0, reset, 80, false), State{})
	as, st := run(status(t0+900, reset+100*3600, 3, false), st)
	if len(as) != 1 || as[0].ID != "reset" || st.Window != reset+100*3600 {
		t.Fatalf("early reset: %v %+v", ids(as), st)
	}
}

func TestUndeliveredRetries(t *testing.T) {
	reset := t0 + 100*3600
	as, st := Evaluate(status(t0, reset, 77, false), State{}, DefaultRules())
	if len(as) != 1 {
		t.Fatalf("want 1, got %v", ids(as))
	}
	// Not marked (send failed): fires again next run.
	if as, _ := Evaluate(status(t0+900, reset, 77, false), st, DefaultRules()); len(as) != 1 || as[0].ID != "d7-75" {
		t.Fatalf("retry: %v", ids(as))
	}
}

func TestNoDataNoAlerts(t *testing.T) {
	as, st := Evaluate(calc.Status{Now: time.Unix(t0, 0)}, State{Window: 5}, DefaultRules())
	if len(as) != 0 || st.Window != 5 {
		t.Fatalf("%v %+v", ids(as), st)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "state.json")
	in := State{Window: 42, Fired: map[string]bool{"d7-50": true}}
	if err := Save(p, in); err != nil {
		t.Fatal(err)
	}
	out, err := Load(p)
	if err != nil || out.Window != 42 || !out.Fired["d7-50"] {
		t.Fatalf("%+v %v", out, err)
	}
	if z, err := Load(filepath.Join(t.TempDir(), "missing.json")); err != nil || z.Window != 0 {
		t.Fatalf("missing: %+v %v", z, err)
	}
}
