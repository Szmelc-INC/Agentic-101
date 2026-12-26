package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	"github.com/Szmelc-INC/Agentic-101/internal/autopilot"
	bconfig "github.com/Szmelc-INC/Agentic-101/internal/budget/config"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/ui"
)

type apUnits struct{ stopped, kicked int }

func (*apUnits) Running(context.Context) []string                    { return []string{"ap-t-0001.service"} }
func (*apUnits) Active(_ context.Context, u string) bool             { return u == "ap-t-0001.service" }
func (*apUnits) Spawn(context.Context, autopilot.Job) error          { return nil }
func (u *apUnits) Stop(context.Context, ...string) error             { u.stopped++; return nil }
func (u *apUnits) Kick(context.Context) error                        { u.kicked++; return nil }
func (*apUnits) Disable(context.Context) error                       { return nil }
func (*apUnits) Set(context.Context, string, []string, string) error { return nil }
func (*apUnits) LastLog(context.Context, string) string              { return "step two" }
func (*apUnits) Plan(context.Context, bool) (plan.Result, error) {
	return plan.Result{Tier: "HIGH", Agents: 2, U5: 0.25, U7: 0.5, M5: 90, Src: "live"}, nil
}
func (*apUnits) List(context.Context) ([]autopilot.Task, error) {
	return []autopilot.Task{
		{ID: "T-0001", Kind: "task", Title: "running one", Status: "doing", Prio: "P1", Tags: []string{"autopilot"}, Assignee: "autopilot"},
		{ID: "T-0002", Kind: "task", Title: "next one", Status: "todo", Prio: "P1", Tags: []string{"autopilot"}},
		{ID: "T-0003", Kind: "task", Title: "other", Status: "todo", Prio: "P2", Tags: []string{"autopilot"}},
	}, nil
}

func TestAutopilotScreen(t *testing.T) {
	cfg := autopilot.DefaultConfig()
	cfg.StateDir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(cfg.StateDir, "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	u := &apUnits{}
	eng := &autopilot.Engine{Cfg: cfg, St: autopilot.State{Dir: cfg.StateDir, Now: time.Now}, Tasks: u, Budget: u, Units: u}

	r := fixture(t)
	m := New(Options{St: ui.New(bconfig.Default().Colors), NoColor: true, Tab: "autopilot",
		Now: func() time.Time { return t0 }, Gather: func(context.Context) state.Report { return r }})
	scr := m.screens[m.active].(*autopilotScreen)
	scr.eng = eng
	m = send(t, m, tea.WindowSizeMsg{Width: 120, Height: 30})
	// press runs a key and the command it returns.
	press := func(k string) {
		t.Helper()
		nm, c := m.Update(typ(k)[0])
		m = nm.(Model)
		if c != nil {
			m = send(t, m, c())
		}
	}
	// The load result must arrive although another tab is active.
	load := scr.do(nil)
	m = send(t, m, typ("1")...)
	m = send(t, m, load())
	m = send(t, m, typ("7")...)
	want(t, view(m), "autopilot", "25%", "T-0001", "running one", "step two", "Queue (2)", "next one", "other")

	press("+")
	want(t, view(m), "workers 1/3", "worker cap raised")
	press("m")
	want(t, view(m), "mode ECO")
	press("p")
	want(t, view(m), "paused")
	press("p")
	if want(t, view(m), "resumed"); u.kicked != 1 {
		t.Fatalf("kicked %d", u.kicked)
	}
	press("x")
	want(t, view(m), "stop T-0001?")
	press("n")
	if u.stopped != 0 {
		t.Fatal("stopped without confirmation")
	}
	press("x")
	press("y")
	if want(t, view(m), "stopping T-0001"); u.stopped != 1 {
		t.Fatalf("stopped %d", u.stopped)
	}
	m = send(t, m, typ("/next")...)
	want(t, view(m), "Queue (1)")
	if n := strings.Count(m.View(), "\n") + 1; n > 30 {
		t.Fatalf("%d lines", n)
	}
}

func TestTabBarNarrow(t *testing.T) {
	r := fixture(t)
	m := New(Options{St: ui.New(bconfig.Default().Colors), NoColor: true, Now: func() time.Time { return t0 },
		Gather: func(context.Context) state.Report { return r }})
	m = send(t, m, reportMsg{r}, tea.WindowSizeMsg{Width: 60, Height: 20})
	want(t, view(m), "[1] Status", "[7]", "updated")
	notWant(t, view(m), "Autopilot")
}
