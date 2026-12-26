package tui

import (
	"context"
	"os"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	"github.com/Szmelc-INC/Agentic-101/internal/autopilot"
)

// autopilotScreen shows the worker pool and flips its switches.
type autopilotScreen struct {
	env     Env
	eng     *autopilot.Engine // nil until a state directory exists
	err     error
	view    *autopilot.View
	loading bool
	filter  string
	cursor  int    // selected worker
	confirm string // worker id waiting for y
	flash   string
}

const autopilotTitle = "Autopilot"

type autopilotMsg struct {
	view  autopilot.View
	flash string
}

func (autopilotMsg) ScreenTitle() string { return autopilotTitle }

func (s *autopilotScreen) Configure(e Env)    { s.env = e }
func (s *autopilotScreen) Title() string      { return autopilotTitle }
func (s *autopilotScreen) SetFilter(f string) { s.filter = f }

func (s *autopilotScreen) Keys() []Key {
	return []Key{{"p", "pause / resume"}, {"m", "next mode"}, {"+/-", "worker cap"}, {"t", "tick now"}, {"↑/↓ j/k", "select worker"}, {"x", "stop worker"}}
}

// open connects to the autopilot; it stays closed on machines that don't use
// it, so the TUI never runs a task CLI nobody set up.
func (s *autopilotScreen) open() bool {
	if s.eng != nil {
		return true
	}
	var cfg autopilot.Config
	if cfg, s.err = autopilot.LoadConfig(autopilot.ConfigPath()); s.err != nil {
		return false
	}
	if _, err := os.Stat(cfg.StateDir); err != nil {
		return false
	}
	s.eng = autopilot.New(cfg)
	return true
}

// do runs an action (nil = just reload) and loads a fresh view, off the UI loop.
func (s *autopilotScreen) do(act func(context.Context) (string, error)) tea.Cmd {
	if !s.open() || (act == nil && s.loading) {
		return nil
	}
	s.loading = true
	eng := s.eng
	return func() tea.Msg {
		var m autopilotMsg
		if act != nil {
			var err error
			if m.flash, err = act(context.Background()); err != nil {
				m.flash = "failed: " + err.Error()
			}
		}
		m.view = eng.Look(context.Background(), 30)
		return m
	}
}

func (s *autopilotScreen) Update(msg tea.Msg, _ *state.Report) (Screen, tea.Cmd) {
	switch msg := msg.(type) {
	case ReportMsg:
		return s, s.do(nil)
	case autopilotMsg:
		s.loading, s.view = false, &msg.view
		if msg.flash != "" {
			s.flash = msg.flash
		}
		s.cursor = max(0, min(s.cursor, len(msg.view.Workers)-1))
	case tea.KeyMsg:
		return s, s.key(msg.String())
	}
	return s, nil
}

func (s *autopilotScreen) key(k string) tea.Cmd {
	if s.eng == nil || s.view == nil {
		return nil
	}
	eng, v := s.eng, s.view
	if id := s.confirm; id != "" {
		s.confirm, s.flash = "", ""
		if k != "y" {
			return nil
		}
		return s.do(func(ctx context.Context) (string, error) { return "stopping " + id, eng.StopWorker(ctx, id) })
	}
	s.flash = ""
	switch k {
	case "up", "k":
		s.cursor = max(0, s.cursor-1)
	case "down", "j":
		s.cursor = max(0, min(len(v.Workers)-1, s.cursor+1))
	case "x":
		if s.cursor < len(v.Workers) {
			s.confirm = v.Workers[s.cursor].ID
		}
	case "p":
		if v.State == "paused" {
			return s.do(func(ctx context.Context) (string, error) { return "resumed", eng.Resume(ctx) })
		}
		return s.do(func(context.Context) (string, error) { return "paused: running workers finish their task", eng.Pause() })
	case "t":
		return s.do(func(ctx context.Context) (string, error) { return "tick started", eng.Units.Kick(ctx) })
	case "m":
		next := autopilot.Modes[(slices.Index(autopilot.Modes, v.Mode)+1)%len(autopilot.Modes)]
		return s.do(func(context.Context) (string, error) { return "mode " + next, eng.SetMode(next) })
	case "+", "=":
		return s.do(func(context.Context) (string, error) { return "worker cap raised", eng.SetMax(v.Max + 1) })
	case "-":
		return s.do(func(context.Context) (string, error) { return "worker cap lowered", eng.SetMax(max(0, v.Max-1)) })
	}
	return nil
}

func (s *autopilotScreen) View(_ *state.Report, w, h int) string {
	st := s.env.St
	switch {
	case s.err != nil:
		return st.Danger.Render(s.err.Error())
	case s.eng == nil:
		return st.Dim.Render("the autopilot is not set up on this machine: see docs/agentic-autopilot.md")
	case s.view == nil:
		return st.Dim.Render("loading…")
	}
	v := s.view
	note := s.flash
	if s.confirm != "" {
		note = st.Danger.Render("stop " + s.confirm + "? y = yes, any other key = no")
	}
	top := strings.TrimRight(autopilot.RenderBudget(st, s.eng.Cfg, *v), "\n") + "\n" + note + "\n" + st.Header.Render("Workers") + "\n"
	if len(v.Workers) == 0 {
		top += st.Dim.Render("  none running") + "\n"
	}
	for i, wk := range v.Workers {
		mark := "  "
		if i == s.cursor {
			mark = st.Accent.Bold(true).Render("▸ ")
		}
		top += mark + autopilot.RenderWorker(st, wk) + "\n"
	}
	room := max(2, h-strings.Count(top, "\n")-2) // the queue and the log share what is left
	logs := min(len(v.Log), room/3)
	var q []string
	for _, it := range v.Queue {
		if contains(s.filter, it.ID, it.Title, it.Prio) {
			q = append(q, "  "+autopilot.RenderQueued(st, it))
		}
	}
	b := top + st.Header.Render("Queue") + " " + st.Dim.Render("("+itoa(len(q))+")") + "\n"
	b += strings.Join(q[:min(len(q), room-logs)], "\n") + "\n" + st.Header.Render("Log") + "\n"
	for _, l := range v.Log[len(v.Log)-logs:] {
		b += "  " + autopilot.RenderLog(st, l) + "\n"
	}
	return clip(b, w, h)
}

func init() {
	RegisterScreen(70, func() Screen { return &autopilotScreen{} })
}
