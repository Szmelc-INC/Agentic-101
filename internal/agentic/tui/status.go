package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	"github.com/Szmelc-INC/Agentic-101/internal/provider"
	"github.com/Szmelc-INC/Agentic-101/internal/session"
)

type agentRow struct{ runner, task, session, last string }

// statusScreen: providers with gauges, tier, running agents.
type statusScreen struct {
	env    Env
	filter string
	agents []agentRow
}

func (s *statusScreen) Configure(e Env) { s.env = e }
func (s *statusScreen) Title() string   { return "Status" }
func (s *statusScreen) Keys() []Key     { return nil }
func (s *statusScreen) SetFilter(f string) {
	s.filter = f
}

func (s *statusScreen) Update(msg tea.Msg, r *state.Report) (Screen, tea.Cmd) {
	if _, ok := msg.(ReportMsg); ok {
		s.agents = collectAgents(r)
	}
	return s, nil
}

// collectAgents lists tasks that are doing under a runner other than main,
// with the last line of that runner's log in the same session.
func collectAgents(r *state.Report) []agentRow {
	var out []agentRow
	for _, ss := range r.Sessions {
		for _, t := range ss.Tasks {
			if t.Status != session.Doing || t.Runner == "" || t.Runner == "main" {
				continue
			}
			row := agentRow{runner: t.Runner, task: t.Task, session: ss.ID}
			if ls := tailLines(filepath.Join(ss.Dir, "logs", filepath.Base(t.Runner)+".md"), 1); len(ls) > 0 {
				row.last = ls[0]
			}
			out = append(out, row)
		}
	}
	return out
}

func (s *statusScreen) View(r *state.Report, w, h int) string {
	st := s.env.St
	if r.At.IsZero() {
		return st.Dim.Render("loading…")
	}
	var b strings.Builder
	gw := 20
	if w < 70 {
		gw = 10
	}
	shown := 0
	for _, p := range r.Providers {
		if !contains(s.filter, p.Provider, p.Kind, p.State, p.Summary) {
			continue
		}
		shown++
		fmt.Fprintf(&b, "%s  %s", st.Bold.Render(fmt.Sprintf("%-8s", p.Provider)), badge(s, p.State))
		if p.Source != "" {
			fmt.Fprintf(&b, "  %s", st.Dim.Render("source "+p.Source))
		}
		b.WriteString("\n")
		for _, win := range p.Windows {
			if win.Used < 0 {
				fmt.Fprintf(&b, "  %-4s %s  %s\n", win.Name, st.Dim.Render(strings.Repeat("░", gw)), st.Dim.Render(" n/a"))
				continue
			}
			fmt.Fprintf(&b, "  %-4s %s %s  %s\n", win.Name, st.Gauge(win.Used*100, -1, gw), st.Pct(win.Used*100, 101),
				st.Dim.Render(resetText(win.ResetAt, r.At)))
		}
		if line := tierLine(s, p); line != "" {
			b.WriteString("  " + line + "\n")
		}
		if p.Summary != "" {
			fmt.Fprintf(&b, "  %s\n", st.Silver.Render(p.Summary))
		}
		if p.Err != "" {
			fmt.Fprintf(&b, "  %s\n", st.Danger.Render(p.Err))
		}
		b.WriteString("\n")
	}
	if shown == 0 {
		b.WriteString(st.Dim.Render("no providers match") + "\n\n")
	}
	b.WriteString(st.Header.Render("Agents") + "\n")
	n := 0
	for _, a := range s.agents {
		if !contains(s.filter, a.runner, a.task, a.session) {
			continue
		}
		n++
		line := fmt.Sprintf("  %s  %s  %s", st.Accent.Bold(true).Render(fmt.Sprintf("%-14s", a.runner)), st.Silver.Render("doing"), a.task)
		if a.last != "" {
			line += "  " + st.Dim.Render(a.last)
		}
		b.WriteString(line + "\n")
	}
	if n == 0 {
		b.WriteString(st.Dim.Render("  none (a task counts when it is `doing` under a runner other than main)") + "\n")
	}
	for _, e := range r.Errors {
		b.WriteString(st.Danger.Render(e) + "\n")
	}
	return b.String()
}

func tierLine(s *statusScreen, p provider.Status) string {
	if p.Extra == nil {
		return ""
	}
	tier, ok := p.Extra["tier"]
	if !ok {
		return ""
	}
	st := s.env.St
	parts := []string{st.Header.Render("tier ") + st.Highlight.Render(fmt.Sprint(tier))}
	if a, ok := p.Extra["agents"]; ok {
		parts = append(parts, "max agents "+st.Bold.Render(fmt.Sprint(a)))
	}
	if e, ok := p.Extra["effort_shift"]; ok {
		parts = append(parts, "effort shift "+fmt.Sprintf("%+d", toInt(e)))
	}
	if v, ok := p.Extra["resume_at"]; ok && fmt.Sprint(v) != "" {
		parts = append(parts, "resume "+fmt.Sprint(v))
	}
	return strings.Join(parts, "   ")
}

func toInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	}
	return 0
}

func badge(s *statusScreen, state string) string {
	switch state {
	case provider.StateOK:
		return s.env.St.Accent.Bold(true).Render(state)
	case provider.StateLimited, provider.StateDown:
		return s.env.St.Danger.Bold(true).Render(state)
	}
	return s.env.St.Silver.Render(state)
}
