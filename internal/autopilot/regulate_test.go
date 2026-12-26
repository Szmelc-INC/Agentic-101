package autopilot

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
)

func TestRegulateStep(t *testing.T) {
	c := DefaultConfig()
	prev := RegSample{At: 10000, U5: 0.30, U7: 0.5, H7: 20, M5: 200}
	base := RegState{Level: 1, Window: window(prev), Last: prev}
	at := func(u5, h7 float64, m5 int) RegSample { // 30 min after prev
		return RegSample{At: prev.At + 1800, U5: u5, U7: 0.5, H7: h7, M5: m5}
	}
	cases := []struct {
		name    string
		st      RegState
		s       RegSample
		running int
		want    int
	}{
		{"under target → up", base, at(0.32, 20, 170), 1, 2},
		{"in band holds", base, at(0.32, 100, 170), 1, 1},
		{"over target → down", RegState{Level: 3, Window: base.Window, Last: prev}, at(0.40, 100, 170), 2, 2},
		{"hold limit ahead → down two", RegState{Level: 3, Window: base.Window, Last: prev}, at(0.50, 20, 170), 2, 1},
		{"starved pool does not climb", RegState{Level: 2, Window: base.Window, Last: prev}, at(0.32, 20, 170), 0, 2},
		{"past spawn stop holds", RegState{Level: 3, Window: base.Window, Last: prev}, at(0.90, 20, 170), 2, 3},
		{"frozen after reversals", RegState{Level: 1, Window: base.Window, Last: prev, Reversals: 3}, at(0.32, 20, 170), 1, 1},
		{"too soon holds", base, RegSample{At: prev.At + 300, U5: 0.31, U7: 0.5, H7: 20, M5: 195}, 1, 1},
		{"5h reset → default level", RegState{Level: 4, Window: base.Window, Last: prev}, at(0.05, 20, 290), 3, 1},
		{"top of the ladder holds", RegState{Level: len(Ladder) - 1, Window: base.Window, Last: prev}, at(0.32, 20, 170), 4, len(Ladder) - 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, d := c.regulateStep(tc.st, tc.s, tc.running, 0.1)
			if d.To != tc.want {
				t.Fatalf("level %d, want %d (%s)", d.To, tc.want, d)
			}
		})
	}
}

func TestRegulateCountsReversals(t *testing.T) {
	c := DefaultConfig()
	prev := RegSample{At: 10000, U5: 0.30, U7: 0.5, H7: 100, M5: 200}
	st := RegState{Level: 2, Window: window(prev), Last: prev, LastDir: 1}
	st, d := c.regulateStep(st, RegSample{At: 11800, U5: 0.40, U7: 0.5, H7: 100, M5: 170}, 1, 0.1)
	if d.To != 1 || st.Reversals != 1 || st.LastDir != -1 {
		t.Fatalf("got %+v / %s", st, d)
	}
}

func TestRegulateWritesCapAndMode(t *testing.T) {
	e, _ := engine(t, plan.Result{Tier: "MAX", Agents: 5, U5: 0.32, U7: 0.5, H7: 20, M5: 170, Src: "live"})
	e.Cfg.Limits.RegulateEveryS = 1800
	prev := RegSample{At: e.St.Now().Unix() - 1800, U5: 0.30, U7: 0.5, H7: 20, M5: 200}
	b, _ := json.Marshal(RegState{Level: 1, Window: window(prev), Last: prev})
	if err := e.St.Put("regulate.json", string(b)); err != nil {
		t.Fatal(err)
	}
	p, _ := e.Budget.Plan(context.Background(), true)
	d, ok := e.Regulate(context.Background(), p, 1, true)
	if !ok || d.To != 2 {
		t.Fatalf("decision %v %s", ok, d)
	}
	if e.MaxWorkers() != 1 || e.Mode() != "HIGH" {
		t.Fatalf("cap %d mode %s, want 1 HIGH", e.MaxWorkers(), e.Mode())
	}
	if _, ok := e.Regulate(context.Background(), p, 1, false); ok {
		t.Fatal("ran again inside its cadence")
	}
}

func TestReviewSpawnsOncePerDay(t *testing.T) {
	e, u := engine(t, plan.Result{Tier: "MAX", Agents: 5, U5: 0.2, U7: 0.5, H7: 50, M5: 200, Src: "live"})
	e.Cfg.Limits.ReviewEveryS = 86400
	_ = e.St.Put("rank.for", e.St.Now().Unix()+200*60)
	for range 2 {
		if err := e.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	for _, j := range u.jobs {
		if j.ID == RoleReview {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("review spawned %d times, want 1 (jobs %v)", n, u.jobs)
	}
}
