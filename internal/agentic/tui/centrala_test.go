package tui

import (
	"context"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	bconfig "github.com/Szmelc-INC/Agentic-101/internal/budget/config"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/ui"
	"github.com/Szmelc-INC/Agentic-101/internal/centrala"
	tea "github.com/charmbracelet/bubbletea"
)

func TestCentralaScreen(t *testing.T) {
	root := centrala.Root(t.TempDir())
	t.Setenv("CENTRALA_ROOT", string(root))
	old, _ := root.Create("old", "old mission", "/a", t0)
	_, _ = root.Create("new", "newest mission\nmore", "/b", t0.Add(time.Minute))

	r := fixture(t)
	m := New(Options{St: ui.New(bconfig.Default().Colors), NoColor: true, Tab: "centrala",
		Now: func() time.Time { return t0 }, Gather: func(context.Context) state.Report { return r }})
	m = send(t, send(t, m, tea.WindowSizeMsg{Width: 120, Height: 30}), reportMsg{r})
	if m.screens[m.active].Title() != "Centrala" {
		t.Fatalf("Tab option: active = %s", m.screens[m.active].Title())
	}
	v := view(m)
	want(t, v, "WORKSPACE", old.Name, "newest mission", "from /b") // newest selected first
	m = send(t, m, typ("j")...)
	m = send(t, m, typ("d")...)
	want(t, view(m), "marked done", "from /a")
	if w, _ := centrala.Load(old.Path); w.Status != centrala.StatusDone {
		t.Fatalf("d did not mark done: %s", w.Status)
	}
}
