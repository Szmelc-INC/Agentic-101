// Package tui is the full-screen `agentic tui`: a tab bar over pluggable
// Screens that all render one state.Report. New milestones add a tab with
// RegisterScreen from an init(); the core (this package's model) never changes.
package tui

import (
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/ui"
)

// Key is one key hint shown in the footer and the help overlay.
type Key struct{ Keys, Desc string }

// Screen is one tab. Update receives every key the core did not consume
// (and ReportMsg whenever a fresh Report arrived); View must return at most
// height lines of at most width cells.
type Screen interface {
	Title() string
	Update(msg tea.Msg, r *state.Report) (Screen, tea.Cmd)
	View(r *state.Report, width, height int) string
	Keys() []Key
}

// ReportMsg is sent to every screen after a refresh landed.
type ReportMsg struct{}

// Addressed messages reach the screen with this title even while another tab
// is active: use it for results of background loads.
type Addressed interface{ ScreenTitle() string }

// Titles lists the tab titles in order, lower case.
func Titles() []string {
	var out []string
	for _, s := range buildScreens(Env{}) {
		out = append(out, strings.ToLower(s.Title()))
	}
	return out
}

// Env is handed to screens that implement Configurable.
type Env struct {
	St      ui.Styles
	NoColor bool
}

// Configurable screens get the shared styles once, right after creation.
type Configurable interface{ Configure(Env) }

// Filterer screens react to the `/` filter (empty string clears it).
type Filterer interface{ SetFilter(string) }

type regEntry struct {
	order int
	weak  bool // placeholder: a real screen with the same order replaces it
	f     func() Screen
}

var registry []regEntry

// RegisterScreen adds a tab; tabs are ordered by order (built-ins: Status 10,
// Sessions 20, Profiles 30, Backups 40, ARMY 50). Registering an order that
// is already taken replaces the earlier screen.
func RegisterScreen(order int, f func() Screen) { register(regEntry{order: order, f: f}) }

func registerWeak(order int, f func() Screen) { register(regEntry{order: order, weak: true, f: f}) }

func register(e regEntry) {
	for i, o := range registry {
		if o.order != e.order {
			continue
		}
		if e.weak && !o.weak {
			return // never let a placeholder replace a real screen
		}
		registry[i] = e
		return
	}
	registry = append(registry, e)
}

func buildScreens(env Env) []Screen {
	es := append([]regEntry(nil), registry...)
	sort.SliceStable(es, func(i, j int) bool { return es[i].order < es[j].order })
	out := make([]Screen, 0, len(es))
	for _, e := range es {
		s := e.f()
		if c, ok := s.(Configurable); ok {
			c.Configure(env)
		}
		out = append(out, s)
	}
	return out
}

// placeholder fills a tab a later milestone owns.
type placeholder struct {
	env       Env
	title     string
	milestone string
	what      string
}

func (p *placeholder) Configure(e Env) { p.env = e }
func (p *placeholder) Title() string   { return p.title }
func (p *placeholder) Keys() []Key     { return nil }
func (p *placeholder) Update(tea.Msg, *state.Report) (Screen, tea.Cmd) {
	return p, nil
}
func (p *placeholder) View(_ *state.Report, w, h int) string {
	var b strings.Builder
	b.WriteString(p.env.St.Header.Render(p.title) + "\n\n")
	b.WriteString(p.env.St.Silver.Render("Not built yet: "+p.what) + "\n")
	b.WriteString(p.env.St.Dim.Render("Planned for milestone "+p.milestone+" (see docs/ROADMAP.md).") + "\n")
	return b.String()
}

func init() {
	RegisterScreen(10, func() Screen { return &statusScreen{} })
	RegisterScreen(20, func() Screen { return &sessionsScreen{} })
	registerWeak(30, func() Screen {
		return &placeholder{title: "Profiles", milestone: "M3", what: "agent profiles (rules, plugins, models) and `agentic profile use`"}
	})
	registerWeak(40, func() Screen {
		return &placeholder{title: "Backups", milestone: "M4", what: "backup runs, restore and schedules"}
	})
	registerWeak(50, func() Screen {
		return &placeholder{title: "ARMY", milestone: "M5", what: "provider limits, ledger and queue"}
	})
}
