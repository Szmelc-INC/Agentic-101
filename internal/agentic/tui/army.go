package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	"github.com/Szmelc-INC/Agentic-101/internal/army"
	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

func init() { RegisterScreen(50, func() Screen { return &armyScreen{store: army.Store{}} }) }

// armyScreen is the ARMY tab: every provider's windows and state, the work
// queue derived from the session boards, and the newest ledger error.
// Each fresh Report is merged into the ledger, like `agentic army status`.
type armyScreen struct {
	env     Env
	store   army.Store
	filter  string
	lastErr army.LastError
	ledgErr string
}

func (a *armyScreen) Configure(e Env)    { a.env = e }
func (a *armyScreen) SetFilter(f string) { a.filter = f }
func (a *armyScreen) Title() string      { return "ARMY" }
func (a *armyScreen) Keys() []Key {
	return []Key{{"r", "re-probe all providers"}, {"/", "filter providers"}}
}
func (a *armyScreen) Update(msg tea.Msg, r *state.Report) (Screen, tea.Cmd) {
	if _, ok := msg.(ReportMsg); ok && r != nil && len(r.Providers) > 0 {
		l, err := a.store.Update(r.Providers)
		a.ledgErr = ""
		if err != nil {
			a.ledgErr = "ledger: " + err.Error()
		}
		a.lastErr = l.LastError()
	}
	return a, nil
}

func (a *armyScreen) View(r *state.Report, w, h int) string {
	s := a.env.St
	var b strings.Builder
	b.WriteString(s.Header.Render("ARMY") + "\n\n")
	if r == nil {
		return b.String() + s.Dim.Render("loading…")
	}
	rows := [][]string{}
	for _, p := range r.Providers {
		if !contains(a.filter, p.Provider, p.Kind, p.State) {
			continue
		}
		names, used, resets := []string{}, []string{}, []string{}
		for _, win := range p.Windows {
			names = append(names, win.Name)
			if win.Used < 0 || win.Origin != provider.OriginMeasured && win.Origin != provider.OriginEstimated {
				used = append(used, "?")
			} else {
				used = append(used, fmt.Sprintf("%.0f", win.Used*100))
			}
			if !win.ResetAt.IsZero() {
				resets = append(resets, win.ResetAt.Local().Format("15:04"))
			}
		}
		rows = append(rows, []string{p.Provider, p.Kind, orDash(strings.Join(names, " / ")),
			orDash(strings.Join(used, "/")), orDash(firstOf(resets)), a.state(p.State), p.Source})
	}
	b.WriteString(s.Table([]string{"PROVIDER", "KIND", "WINDOW", "USED%", "RESETS", "STATE", "SOURCE"}, rows,
		map[int]bool{3: true}))
	for _, p := range r.Providers {
		if p.Err != "" && contains(a.filter, p.Provider) {
			b.WriteString(s.Danger.Render("  "+p.Provider+": "+p.Err) + "\n")
		}
	}
	q := army.FromSessions(r.Sessions)
	fmt.Fprintf(&b, "\n%s %d waiting  %d gated  %d running", s.Header.Render("queue"), len(q.Waiting), len(q.Gated), len(q.Running))
	if a.lastErr.Provider != "" {
		fmt.Fprintf(&b, "  %s", s.Dim.Render(fmt.Sprintf("last error: %s %s (%s)", a.lastErr.Provider,
			trunc(a.lastErr.Error, 60), ago(a.lastErr.At, r.At))))
	}
	b.WriteString("\n")
	for _, it := range q.Running {
		fmt.Fprintf(&b, "  %s %s %s\n", s.Accent.Render("▶ "+orDash(it.Runner)), it.ID, s.Silver.Render(trunc(it.Task.Task, 60)))
	}
	for _, it := range q.Waiting {
		fmt.Fprintf(&b, "  %s %s %s\n", s.Dim.Render("· "+orDash(it.Runner)), it.ID, trunc(it.Task.Task, 60))
	}
	if a.ledgErr != "" {
		b.WriteString(s.Danger.Render(a.ledgErr) + "\n")
	}
	return clip(b.String(), w, h)
}

func (a *armyScreen) state(st string) string {
	switch st {
	case provider.StateOK:
		return a.env.St.Accent.Render(st)
	case provider.StateDown, provider.StateLimited:
		return a.env.St.Danger.Render(st)
	}
	return a.env.St.Silver.Render(st)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func firstOf(xs []string) string {
	if len(xs) == 0 {
		return ""
	}
	return xs[0]
}
