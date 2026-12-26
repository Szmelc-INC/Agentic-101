package zai

import (
	"context"
	"math"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

func at(s string) time.Time {
	t, err := time.ParseInLocation(time.DateTime, s, utc8)
	if err != nil {
		panic(err)
	}
	return t
}

func req(when, model string, in, cached, out int64) row {
	return row{At: at(when).UnixMilli(), Model: model, Status: "completed", Input: in, Cached: cached, Output: out}
}

func fail(when, msg string) row {
	return row{At: at(when).UnixMilli(), Model: "GLM-5.3", Status: "error", Error: msg}
}

func eval(now string, rows ...row) provider.Status {
	var st provider.Status
	evaluate(&st, rows, "lite", plans["lite"], at(now))
	return st
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestCredits(t *testing.T) {
	for _, c := range []struct {
		name string
		r    row
		want float64
	}{
		{"peak", req("2026-12-23 14:00:00", "GLM-5.3", 20000, 10000, 10000), 6.9 + 1.7 + 24},
		{"off-peak at 18:00", req("2026-12-23 18:00:00", "GLM-5.3", 20000, 10000, 10000), (6.9 + 1.7 + 24) / 2},
		{"weekend", req("2026-12-26 15:00:00", "GLM-5.4", 10000, 0, 10000), (4.6 + 16) / 2},
		{"flash promo", req("2026-12-23 15:00:00", "GLM-5.3-Flash", 10000, 0, 10000), 1.15 + 4},
		{"flash after promo", req("2027-02-01 15:00:00", "GLM-5.3-Flash", 10000, 0, 10000), 2.3 + 8},
		{"unknown model", req("2026-12-23 15:00:00", "GLM-9", 10000, 0, 0), 6.9},
	} {
		if got := credits(c.r); !near(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

const (
	err5h   = "[1308][Usage limit reached for 5 hour. Your limit will reset at 2026-12-26 13:20:07][x]"
	errWeek = "[1310][Weekly/Monthly Limit Exhausted. Your limit will reset at 2026-11-28 04:14:15][x]"
)

func TestWindows(t *testing.T) {
	// 1,000,000 output tokens of GLM-5.3 off-peak = 1200 credits.
	old, cur := req("2026-12-26 01:00:00", "GLM-5.3", 0, 0, 1e6), req("2026-12-26 07:00:00", "GLM-5.3", 0, 0, 1e6)
	st := eval("2026-12-26 08:00:00", old, cur)
	w5, w7 := st.Windows[0], st.Windows[1]
	if st.State != provider.StateOK || !near(w5.Used, 0.6) || !w5.ResetAt.Equal(at("2026-12-26 12:00:00")) || w5.Origin != provider.OriginEstimated {
		t.Errorf("5h %+v state %s", w5, st.State)
	}
	if !near(w7.Used, 0.24) || !w7.ResetAt.IsZero() {
		t.Errorf("7d %+v", w7)
	}
	// Window over: nothing used, no reset.
	if w := eval("2026-12-26 12:00:00", old, cur).Windows[0]; w.Used != 0 || !w.ResetAt.IsZero() {
		t.Errorf("closed window %+v", w)
	}
	// An old weekly error anchors the week: Saturdays 04:14:15.
	w7 = eval("2026-12-26 08:00:00", fail("2026-11-27 03:04:00", errWeek), old, cur).Windows[1]
	if !near(w7.Used, 0.12) || !w7.ResetAt.Equal(at("2027-01-02 04:14:15")) || w7.Origin != provider.OriginEstimated {
		t.Errorf("anchored 7d %+v", w7)
	}
}

func TestLimited(t *testing.T) {
	cur, lim := req("2026-12-26 09:00:00", "GLM-5.3", 0, 0, 1e6), fail("2026-12-26 10:32:00", err5h)
	st := eval("2026-12-26 11:00:00", cur, lim)
	if w := st.Windows[0]; st.State != provider.StateLimited || w.Used != 1 || w.Origin != provider.OriginMeasured || !w.ResetAt.Equal(at("2026-12-26 13:20:07")) {
		t.Errorf("limited: %s %+v", st.State, w)
	}
	// After the reset the plan is usable again.
	if st := eval("2026-12-26 13:20:07", cur, lim); st.State != provider.StateOK || st.Windows[0].Used != 0 {
		t.Errorf("after reset: %s %+v", st.State, st.Windows[0])
	}
	// A request served before the announced reset means a restored quota: a new window.
	st = eval("2026-12-26 11:00:00", cur, lim, req("2026-12-26 10:50:00", "GLM-5.3", 0, 0, 1e6))
	if w := st.Windows[0]; st.State != provider.StateOK || !near(w.Used, 0.6) || w.Origin != provider.OriginEstimated || !w.ResetAt.Equal(at("2026-12-26 15:50:00")) {
		t.Errorf("lifted: %s %+v", st.State, w)
	}
	// Later requests stay in that window.
	st = eval("2026-12-26 11:00:00", cur, lim, req("2026-12-26 10:50:00", "GLM-5.3", 0, 0, 1e6), req("2026-12-26 10:55:00", "GLM-5.3", 0, 0, 7e5))
	if w := st.Windows[0]; st.State != provider.StateLean || w.Used != 1 || !w.ResetAt.Equal(at("2026-12-26 15:50:00")) {
		t.Errorf("after lift: %s %+v", st.State, w)
	}
	if st := eval("2026-12-26 11:00:00", cur, fail("2026-12-26 10:00:00", "[1309][expired]")); st.State != provider.StateDown || st.Err == "" {
		t.Errorf("expired: %+v", st)
	}
}

func env(v string) func(string) string { return func(string) string { return v } }

func TestProbe(t *testing.T) {
	db := filepath.Join(t.TempDir(), "db.sqlite")
	s := &Source{DB: db, Getenv: env("pro"), Now: func() time.Time { return at("2026-12-26 08:00:00") }}
	st, err := s.Probe(context.Background())
	if err != nil || st.State != provider.StateUnknown || st.Windows[0].Note != "12000 credits (pro plan)" {
		t.Fatalf("no log: %+v %v", st, err)
	}
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 not installed")
	}
	sql := func(q string) {
		if out, err := exec.Command("sqlite3", "-init", "/dev/null", db, q).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	sql(`create table model_usage(provider_id, model_id, status, started_at, input_tokens, output_tokens, cache_read_input_tokens, error_message)`)
	if st, err := s.Probe(context.Background()); err != nil || st.State != provider.StateUnknown || st.Err != "" {
		t.Fatalf("empty log: %+v %v", st, err)
	}
	ms := time.Date(2026, 12, 25, 23, 0, 0, 0, time.UTC).Format("2006-01-02 15:04:05") // 07:00 UTC+8
	for _, p := range []string{account, "account:zai-start-plan"} {
		sql(`insert into model_usage values('` + p + `','GLM-5.3','completed',unixepoch('` + ms + `')*1000,0,1000000,0,null)`)
	}
	st, err = s.Probe(context.Background())
	if err != nil || st.State != provider.StateOK || !near(st.Windows[0].Used, 0.1) {
		t.Fatalf("probe: %+v %v", st, err)
	}
	s.Getenv = env("gold")
	if st, err := s.Probe(context.Background()); err != nil || st.Err == "" || st.State != provider.StateUnknown {
		t.Fatalf("bad plan: %+v %v", st, err)
	}
}
