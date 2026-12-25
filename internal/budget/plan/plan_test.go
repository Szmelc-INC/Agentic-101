package plan

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
)

// Golden values come from the Python prototype (budget-plan) run with the
// same inputs, NOW=1798200000, TZ=UTC.
var now = time.Unix(1798200000, 0)

func reading(src string, u5 float64, d5 time.Duration, u7 float64, d7 time.Duration) calc.Reading {
	return calc.Reading{Src: src, At: now, U5: u5, R5: now.Add(d5), U7: u7, R7: now.Add(d7)}
}

func TestPlanGolden(t *testing.T) {
	old := time.Local
	time.Local = time.UTC
	defer func() { time.Local = old }()
	h := func(f float64) time.Duration { return time.Duration(f * float64(time.Hour)) }
	cases := []struct {
		name string
		in   calc.Reading
		want Result
	}{
		{"example MAX", reading("live", 0.51, 59*time.Minute, 0.19, h(37.2)),
			Result{"MAX", 5, 1, 0.54, 1.09, 0.51, 0.19, 37.2, 59, "13:00", "live"}},
		{"fallback cap", reading("snapshots", 0.51, 59*time.Minute, 0.19, h(37.2)),
			Result{"NORMAL", 1, 0, 0.54, 1.09, 0.51, 0.19, 37.2, 59, "13:00", "snapshots FALLBACK: capped to 1 agent, snapshots undercount"}},
		{"LEAN", reading("live", 0.30, 120*time.Minute, 0.92, h(20)),
			Result{"LEAN", 0, -1, 0.1, 0.2, 0.3, 0.92, 20, 120, "14:01", "live"}},
		{"PAUSE", reading("live", 0.90, 30*time.Minute, 0.50, h(50)),
			Result{"PAUSE", 0, -1, 0.25, 0.5, 0.9, 0.5, 50, 30, "12:31", "live"}},
		{"spawn cutoff", reading("live", 0.82, 30*time.Minute, 0.30, h(50)),
			Result{"HIGH", 0, 0, 0.35, 0.7, 0.82, 0.3, 50, 30, "12:31", "live"}},
		{"SLOW", reading("live", 0.10, 200*time.Minute, 0.80, h(100)),
			Result{"SLOW", 1, -1, 0.05, 0.1, 0.1, 0.8, 100, 200, "15:21", "live"}},
		{"NORMAL", reading("live", 0.10, 200*time.Minute, 0.40, h(60)),
			Result{"NORMAL", 4, 0, 0.25, 0.5, 0.1, 0.4, 60, 200, "15:21", "live"}},
		{"5h reset passed", reading("live", 0, -10*time.Minute, 0.40, h(60)),
			Result{"NORMAL", 4, 0, 0.25, 0.5, 0, 0.4, 60, 0, "11:51", "live"}},
	}
	for _, c := range cases {
		got := Plan(c.in, now, Defaults())
		if got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
}

func TestLineAndJSON(t *testing.T) {
	old := time.Local
	time.Local = time.UTC
	defer func() { time.Local = old }()
	r := Plan(reading("live", 0.51, 59*time.Minute, 0.19, 37*time.Hour+12*time.Minute), now, Defaults())
	want := "MAX agents<=5 effort+1 · I=1.09 P=0.54 · 5h 51% (reset 59m, resume 13:00) · 7d 19% (reset 37.2h) · live"
	if r.Line() != want {
		t.Errorf("line:\n got %s\nwant %s", r.Line(), want)
	}
	b, _ := json.Marshal(r)
	wantJSON := `{"tier":"MAX","agents":5,"effort_shift":1,"P":0.54,"I":1.09,"u5":0.51,"u7":0.19,"h_to_7d_reset":37.2,"min_to_5h_reset":59,"resume_at":"13:00","src":"live"}`
	if string(b) != wantJSON {
		t.Errorf("json:\n got %s\nwant %s", b, wantJSON)
	}
	if pyFloat(20) != "20.0" || pyFloat(0.1) != "0.1" {
		t.Errorf("pyFloat: %s %s", pyFloat(20), pyFloat(0.1))
	}
}

func TestEnvOverride(t *testing.T) {
	env := map[string]string{"BP_RATIO": "0.25", "BP_NMAX": "3", "BP_CHECK": "5"}
	c, err := Defaults().EnvOverride(func(k string) string { return env[k] })
	if err != nil || c.Ratio != 0.25 || c.NMax != 3 || c.Check != 5 || c.Duty != 0.5 {
		t.Fatalf("override: %+v %v", c, err)
	}
	if _, err := Defaults().EnvOverride(func(k string) string {
		if k == "BP_DUTY" {
			return "x"
		}
		return ""
	}); err == nil {
		t.Error("bad BP_DUTY accepted")
	}
}
