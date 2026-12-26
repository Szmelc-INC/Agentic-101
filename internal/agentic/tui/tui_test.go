package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	bconfig "github.com/Szmelc-INC/Agentic-101/internal/budget/config"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/ui"
	"github.com/Szmelc-INC/Agentic-101/internal/provider"
	"github.com/Szmelc-INC/Agentic-101/internal/session"
)

var t0 = time.Date(2026, 12, 25, 15, 0, 0, 0, time.UTC)

func fixture(t *testing.T) state.Report {
	t.Helper()
	root := t.TempDir()
	mk := func(id string, tasks []session.Task) session.Session {
		d := filepath.Join(root, session.Dir, id)
		if err := os.MkdirAll(filepath.Join(d, "logs"), 0o755); err != nil {
			t.Fatal(err)
		}
		return session.Session{ID: id, Slug: id[14:], Dir: d, Title: "TASKS - " + id[14:], Budget: []string{"tier HIGH"},
			Tasks: tasks, Counts: session.Counts(tasks), State: session.State(session.Counts(tasks)), Modified: t0.Add(-10 * time.Minute)}
	}
	a := mk("20261225-1445-orchestrate", []session.Task{
		{ID: "A", Task: "port probe", Runner: "agent-docs", Status: session.Doing},
		{ID: "B", Task: "write tests", Runner: "main", Status: session.Doing},
		{ID: "C", Task: "release", Status: session.Todo},
	})
	b := mk("20261224-0900-refactor", []session.Task{{ID: "1", Task: "split pkg", Status: session.Done}})
	if err := os.WriteFile(filepath.Join(a.Dir, "logs", "agent-docs.md"), []byte("15:40 step one\n15:42 ported probe.go\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.Dir, "logs", "main.md"), []byte("l1\nl2\nl3\nl4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(session.GoalsPath(root), []byte("# Goals\n\n- ship the **TUI**\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return state.Report{
		Root: root, At: t0,
		Providers: []provider.Status{
			{Provider: "claude", Kind: provider.KindSubscription, State: provider.StateOK, Source: "oauth",
				Windows: []provider.Window{{Name: "5h", Used: 0.78, ResetAt: t0.Add(time.Hour)}, {Name: "7d", Used: 0.31}},
				Extra:   map[string]any{"tier": "HIGH", "agents": 3, "effort_shift": 1, "resume_at": "16:04"}},
			{Provider: "gemini", Kind: provider.KindAPI, State: provider.StateDown, Err: "boom 429"},
		},
		Sessions: []session.Session{a, b},
	}
}

func newModel(t *testing.T, r state.Report) Model {
	t.Helper()
	cfg := bconfig.Default()
	m := New(Options{St: ui.New(cfg.Colors), NoColor: true, Refresh: 30 * time.Second,
		Now:    func() time.Time { return t0.Add(5 * time.Second) },
		Gather: func(context.Context) state.Report { return r }})
	return send(t, send(t, m, tea.WindowSizeMsg{Width: 100, Height: 30}), reportMsg{r})
}

func send(t *testing.T, m Model, msgs ...tea.Msg) Model {
	t.Helper()
	for _, msg := range msgs {
		nm, _ := m.Update(msg)
		m = nm.(Model)
	}
	return m
}

func typ(s string) []tea.Msg {
	var out []tea.Msg
	for _, r := range s {
		out = append(out, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return out
}

func key(t tea.KeyType) tea.Msg { return tea.KeyMsg{Type: t} }

func view(m Model) string { return ansi.Strip(m.View()) }

func want(t *testing.T, v string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(v, s) {
			t.Errorf("view lacks %q:\n%s", s, v)
		}
	}
}

func notWant(t *testing.T, v string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if strings.Contains(v, s) {
			t.Errorf("view must not contain %q:\n%s", s, v)
		}
	}
}

func TestStatusScreen(t *testing.T) {
	m := newModel(t, fixture(t))
	v := view(m)
	want(t, v, "[1] Status", "2 Sessions", "3 Profiles", "4 Backups", "5 ARMY", "6 Centrala", "7 Autopilot", "updated 5s ago",
		"claude", "5h", " 78%", "7d", " 31%", "reset", "tier", "HIGH", "max agents 3", "effort shift +1", "resume 16:04",
		"gemini", "boom 429", "Agents", "agent-docs", "port probe", "15:42 ported probe.go", "q quit")
	notWant(t, v, "write tests") // runner main is not an agent
	if lines := strings.Count(m.View(), "\n") + 1; lines > 30 {
		t.Errorf("view has %d lines, want <= 30", lines)
	}
	for _, l := range strings.Split(v, "\n") {
		if w := len([]rune(l)); w > 100 {
			t.Errorf("line wider than 100: %q", l)
		}
	}
}

func TestTabSwitching(t *testing.T) {
	m := newModel(t, fixture(t))
	m = send(t, m, key(tea.KeyTab))
	if m.active != 1 {
		t.Fatalf("tab: active=%d", m.active)
	}
	want(t, view(m), "20261225-1445-orchestrate", "20261224-0900-refactor", "STATE")
	m = send(t, m, key(tea.KeyShiftTab), key(tea.KeyShiftTab))
	if m.active != len(m.screens)-1 { // wraps to the last tab
		t.Fatalf("shift+tab wrap: active=%d", m.active)
	}
	want(t, view(m), "autopilot is not set up") // last tab: Autopilot (no state dir)
	m = send(t, m, key(tea.KeyShiftTab))
	want(t, view(m), "no centrala workspaces") // empty temp HOME
	m = send(t, m, key(tea.KeyShiftTab))
	want(t, view(m), "ARMY", "PROVIDER")
	m = send(t, m, typ("3")...)
	if m.active != 2 {
		t.Fatalf("digit: active=%d", m.active)
	}
	want(t, view(m), "no harness detected") // the real Profiles screen (empty temp HOME)
	m = send(t, m, typ("9")...)             // no tab 9: ignored
	if m.active != 2 {
		t.Fatalf("digit 9: active=%d", m.active)
	}
}

func TestPalette(t *testing.T) {
	m := newModel(t, fixture(t))
	m = send(t, m, typ(":goto 2")...)
	want(t, view(m), ":goto 2")
	m = send(t, m, key(tea.KeyEnter))
	if m.active != 1 || m.mode != modeNormal {
		t.Fatalf("goto 2: active=%d mode=%d", m.active, m.mode)
	}
	m = send(t, m, typ(":status")...)
	m = send(t, m, key(tea.KeyEnter))
	if m.active != 0 {
		t.Fatalf(":status: active=%d", m.active)
	}
	m = send(t, m, typ(":goto 99")...)
	m = send(t, m, key(tea.KeyEnter))
	want(t, view(m), "goto: tab 1..7")
	m = send(t, m, typ(":bogus")...)
	m = send(t, m, key(tea.KeyEnter))
	want(t, view(m), "unknown command: bogus")
	m = send(t, m, typ(":army")...)
	m = send(t, m, key(tea.KeyEnter))
	if m.active != 4 {
		t.Fatalf(":army: active=%d", m.active)
	}
	// esc cancels
	m = send(t, m, typ(":quit")...)
	m = send(t, m, key(tea.KeyEsc))
	if m.quitting || m.mode != modeNormal {
		t.Fatal("esc must cancel the palette")
	}
}

func TestPaletteComplete(t *testing.T) {
	m := newModel(t, fixture(t))
	for in, out := range map[string]string{"gu": "gu", "go": "goto ", "sta": "status ", "se": "sessions ", "s": "s", "re": "refresh ", "ar": "army ", "pro": "profiles "} {
		if got, _ := m.complete(in); got != out {
			t.Errorf("complete(%q)=%q want %q", in, got, out)
		}
	}
	if got, hint := m.complete("s"); got != "s" || !strings.Contains(hint, "status") {
		t.Errorf("s: %q %q", got, hint)
	}
	m = send(t, m, typ(":sess")...)
	m = send(t, m, key(tea.KeyTab))
	want(t, view(m), ":sessions")
}

func TestQuit(t *testing.T) {
	for _, k := range []tea.Msg{typ("q")[0], key(tea.KeyCtrlC)} {
		m := newModel(t, fixture(t))
		nm, cmd := m.Update(k)
		if !nm.(Model).quitting || cmd == nil {
			t.Errorf("%v must quit", k)
		}
	}
	m := newModel(t, fixture(t))
	m = send(t, m, typ(":quit")...)
	_, cmd := m.Update(key(tea.KeyEnter))
	if cmd == nil {
		t.Error(":quit must return tea.Quit")
	}
}

func TestFilter(t *testing.T) {
	m := newModel(t, fixture(t))
	m = send(t, m, key(tea.KeyTab))
	m = send(t, m, typ("/refac")...)
	v := view(m)
	want(t, v, "20261224-0900-refactor", "/refac")
	notWant(t, v, "orchestrate")
	m = send(t, m, key(tea.KeyEnter)) // keep the filter
	v = view(m)
	want(t, v, "filter: refac")
	notWant(t, v, "orchestrate")
	m = send(t, m, key(tea.KeyTab), key(tea.KeyShiftTab)) // switching clears it
	want(t, view(m), "orchestrate")
	m = send(t, m, typ("/zzz")...)
	want(t, view(m), "no session matches")
	m = send(t, m, key(tea.KeyEsc)) // esc clears
	want(t, view(m), "orchestrate")

	// status filter narrows providers and agents
	m = send(t, m, typ("1")...)
	m = send(t, m, typ("/gemini")...)
	v = view(m)
	want(t, v, "gemini")
	notWant(t, v, "HIGH", "agent-docs")
}

func TestSessionBoard(t *testing.T) {
	m := newModel(t, fixture(t))
	m = send(t, m, typ("2")...)
	m = send(t, m, key(tea.KeyDown))
	if m.screens[1].(*sessionsScreen).cursor != 1 {
		t.Fatal("down must move the cursor")
	}
	m = send(t, m, key(tea.KeyUp), key(tea.KeyEnter))
	v := view(m)
	want(t, v, "TASKS - orchestrate", "port probe", "write tests", "agent-docs", "RUNNER", "Goals", "ship the",
		"Logs", "esc back", "lines 1-")
	// nothing else is bound while the board is open, so esc returns to the list
	m = send(t, m, key(tea.KeyEsc))
	v = view(m)
	want(t, v, "20261224-0900-refactor", "STATE")
	notWant(t, v, "Goals")
	if m.active != 1 {
		t.Fatal("esc must stay on the Sessions tab")
	}
}

func TestBoardLogsAndScroll(t *testing.T) {
	r := fixture(t)
	m := newModel(t, r)
	m = send(t, m, typ("2")...)
	m = send(t, m, key(tea.KeyEnter))
	m = send(t, m, tea.WindowSizeMsg{Width: 100, Height: 12})
	v := view(m)
	want(t, v, "lines 1-")
	m = send(t, m, key(tea.KeyPgDown), key(tea.KeyPgDown), key(tea.KeyPgDown))
	v = view(m)
	want(t, v, "l4") // last log line visible after scrolling to the end (main.md keeps only the last 3: l2 l3 l4)
	m = send(t, m, typ("G")...)
	_ = view(m)
	if m.screens[1].(*sessionsScreen).offset < 0 {
		t.Fatal("offset")
	}
}

func TestHelpOverlay(t *testing.T) {
	m := newModel(t, fixture(t))
	m = send(t, m, typ("?")...)
	v := view(m)
	want(t, v, "help", "command palette", "refresh now", "quit")
	notWant(t, v, "[1] Status")
	m = send(t, m, key(tea.KeyEsc))
	want(t, view(m), "[1] Status")
	m = send(t, m, typ(":help")...)
	m = send(t, m, key(tea.KeyEnter))
	want(t, view(m), "command palette")
}

func TestRefreshAndAge(t *testing.T) {
	r := fixture(t)
	n := 0
	cfg := bconfig.Default()
	now := t0
	m := New(Options{St: ui.New(cfg.Colors), NoColor: true, Refresh: 30 * time.Second,
		Now:    func() time.Time { return now },
		Gather: func(context.Context) state.Report { n++; return r }})
	m = send(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
	if !m.loading {
		t.Fatal("must start loading")
	}
	want(t, view(m), "refreshing")
	want(t, view(m), "loading")
	m = send(t, m, reportMsg{r})
	if m.loading {
		t.Fatal("loaded")
	}
	// clock tick before the interval: no fetch
	nm, cmd := m.Update(clockMsg(now.Add(10 * time.Second)))
	if nm.(Model).loading || cmd == nil {
		t.Fatal("tick must only re-arm the clock")
	}
	now = t0.Add(31 * time.Second)
	nm, _ = m.Update(clockMsg(now))
	m = nm.(Model)
	if !m.loading {
		t.Fatal("auto refresh must start after the interval")
	}
	want(t, view(m), "refreshing")
	// `r` while loading does not start a second fetch
	m = send(t, m, typ("r")...)
	m = send(t, m, reportMsg{r})
	m = send(t, m, typ("r")...)
	if !m.loading {
		t.Fatal("r must refresh")
	}
	// the fetch cmd itself calls Gather and yields a reportMsg
	if msg := m.fetchCmd()(); n != 1 {
		t.Fatalf("gather calls=%d (%T)", n, msg)
	} else if _, ok := msg.(reportMsg); !ok {
		t.Fatalf("msg %T", msg)
	}
}

func TestRegisterScreenReplaces(t *testing.T) {
	saved := append([]regEntry(nil), registry...)
	defer func() { registry = saved }()
	RegisterScreen(30, func() Screen { return &placeholder{title: "Real", milestone: "M3"} })
	registerWeak(30, func() Screen { return &placeholder{title: "Weak"} })
	RegisterScreen(60, func() Screen { return &placeholder{title: "Extra"} })
	m := newModel(t, fixture(t))
	want(t, view(m), "3 Real", "6 Extra")
	notWant(t, view(m), "Profiles", "Weak")
}

func TestTailLines(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.md")
	if got := tailLines(p, 2); got != nil {
		t.Fatal("missing file")
	}
	os.WriteFile(p, []byte("a\n\nb\nc\n\n"), 0o644)
	if got := tailLines(p, 2); strings.Join(got, ",") != "b,c" {
		t.Fatalf("%v", got)
	}
}
