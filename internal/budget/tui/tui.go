// Package tui is the live dashboard (`claude-budget tui`), modeled on ULTIMATE-TUI:
// status bar with key chips, F1 help overlay rendered by glamour, and a
// `:` command palette.
package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	gansi "github.com/charmbracelet/glamour/ansi"
	gstyles "github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/config"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/snap"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/ui"
)

type view int

const (
	viewDash view = iota
	viewHistory
)

// commands is the palette registry: name -> description.
var commands = []struct{ name, desc string }{
	{"refresh", "reload data now"},
	{"dash", "dashboard view"},
	{"history", "history table view"},
	{"days", "days N: history range (1-30)"},
	{"help", "toggle the help overlay"},
	{"quit", "leave"},
}

const helpMD = `# claude-budget

Tracks the Claude Code **5h** and **7d** usage windows: live probe (cached) over statusline snapshots.

## Keys

| key | action |
|---|---|
| ` + "`tab`" + ` | switch dashboard / history |
| ` + "`r`" + ` | reload data |
| ` + "`+` / `-`" + ` | history range +/- 1 day |
| ` + "`:`" + ` | command palette |
| ` + "`F1` / `?`" + ` | this help |
| ` + "`esc`" + ` | close overlay |
| ` + "`q` / `ctrl+c`" + ` | quit |

## Palette commands

` + "`refresh` `dash` `history` `days N` `help` `quit`" + `

## Reading the numbers

- **pace line**: where an even burn would be now (elapsed / 168h).
- **you can spend**: what is left per day to land on 100% exactly at reset.
- **projection**: 24h burn rate (or week average) carried to the reset.
- **LEAN**: above the pace line, projected past 100%, or 5h nearly full.
`

type (
	tickMsg time.Time
	loadMsg struct {
		snaps   []snap.Snapshot
		err     error
		reading *calc.Reading
		label   string
	}
)

// Model is the bubbletea model.
type Model struct {
	cfg     config.Config
	s       ui.Styles
	w, h    int
	snaps   []snap.Snapshot
	status  calc.Status
	err     error
	view    view
	days    int
	help    bool
	palette bool
	input   textinput.Model
	note    string
	helpTxt string
	helpW   int
	loaded  time.Time
	live    LiveFunc
	reading *calc.Reading
	label   string
}

// LiveFunc returns a live reading to overlay on the snapshot status (nil =
// snapshots only) and a label naming the source.
type LiveFunc func(now time.Time) (*calc.Reading, string)

// Run starts the dashboard.
func Run(cfg config.Config, s ui.Styles, live LiveFunc) error {
	m := New(cfg, s)
	m.live = live
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	return err
}

// New builds a model.
func New(cfg config.Config, s ui.Styles) *Model {
	in := textinput.New()
	in.Prompt = ":"
	in.Placeholder = "command (tab completes)"
	in.CharLimit = 40
	return &Model{cfg: cfg, s: s, days: 1, input: in}
}

func (m *Model) load() tea.Cmd {
	path, since, live := m.cfg.Snapshots, time.Now().Add(-31*24*time.Hour).Unix(), m.live
	return func() tea.Msg {
		s, err := snap.Load(path, since)
		msg := loadMsg{snaps: s, err: err, label: "snapshots"}
		if live != nil {
			msg.reading, msg.label = live(time.Now())
		}
		return msg
	}
}

// compute builds the status at now: snapshots, plus the live overlay.
func (m *Model) compute(now time.Time) calc.Status {
	st := calc.Compute(m.snaps, now, m.cfg.Params())
	if m.reading != nil {
		st = calc.ApplyLive(st, *m.reading, now, m.cfg.Params())
	}
	st.Source = m.label
	return st
}

func tick() tea.Cmd { return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) }) }

// Init loads data and starts the clock.
func (m *Model) Init() tea.Cmd { return tea.Batch(m.load(), tick()) }

// Update handles messages.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil
	case tickMsg:
		m.status = m.compute(time.Time(msg))
		cmds := []tea.Cmd{tick()}
		if time.Since(m.loaded) >= m.cfg.RefreshEvery() {
			m.loaded = time.Now()
			cmds = append(cmds, m.load())
		}
		return m, tea.Batch(cmds...)
	case loadMsg:
		m.snaps, m.err, m.reading, m.label = msg.snaps, msg.err, msg.reading, msg.label
		m.status = m.compute(time.Now())
		return m, nil
	case tea.KeyMsg:
		if m.palette {
			return m.paletteKey(msg)
		}
		return m.navKey(msg)
	}
	return m, nil
}

func (m *Model) navKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "ctrl+c", "q":
		return m, tea.Quit
	case "esc":
		m.help, m.note = false, ""
	case "f1", "?":
		m.help = !m.help
	case ":":
		m.palette, m.help = true, false
		m.input.SetValue("")
		return m, m.input.Focus()
	case "tab":
		m.view = 1 - m.view
	case "r":
		m.loaded = time.Now()
		m.note = "reloaded"
		return m, m.load()
	case "+", "=":
		m.days = min(30, m.days+1)
	case "-":
		m.days = max(1, m.days-1)
	}
	return m, nil
}

func (m *Model) paletteKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc", "ctrl+c":
		m.palette = false
		m.input.Blur()
		return m, nil
	case "tab":
		if c := matches(m.input.Value()); len(c) > 0 {
			m.input.SetValue(c[0] + " ")
			m.input.CursorEnd()
		}
		return m, nil
	case "enter":
		m.palette = false
		m.input.Blur()
		return m, m.run(m.input.Value())
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(k)
	return m, cmd
}

// run executes a palette command line.
func (m *Model) run(line string) tea.Cmd {
	f := strings.Fields(line)
	if len(f) == 0 {
		return nil
	}
	name := f[0]
	if c := matches(name); len(c) == 1 {
		name = c[0]
	}
	m.note = ""
	switch name {
	case "refresh", "r":
		m.loaded = time.Now()
		m.note = "reloaded"
		return m.load()
	case "dash":
		m.view = viewDash
	case "history":
		m.view = viewHistory
	case "days":
		if len(f) < 2 {
			m.note = "usage: days N"
			return nil
		}
		n, err := strconv.Atoi(f[1])
		if err != nil || n < 1 || n > 30 {
			m.note = "days: 1-30"
			return nil
		}
		m.days, m.view = n, viewHistory
	case "help":
		m.help = !m.help
	case "quit", "q":
		return tea.Quit
	default:
		m.note = "unknown command: " + f[0]
	}
	return nil
}

func matches(prefix string) []string {
	prefix = strings.TrimSpace(prefix)
	var out []string
	for _, c := range commands {
		if strings.HasPrefix(c.name, prefix) {
			out = append(out, c.name)
		}
	}
	return out
}

// View renders the frame.
func (m *Model) View() string {
	if m.w == 0 {
		return "loading…"
	}
	if m.help {
		return lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center, m.helpPanel())
	}
	top := m.topBar()
	bottom := m.bottomBar()
	bodyH := m.h - lipgloss.Height(top) - lipgloss.Height(bottom)
	var body string
	if m.view == viewDash {
		body = m.dash()
	} else {
		body = m.historyView()
	}
	body = lipgloss.NewStyle().Padding(1, 2).Render(body)
	if lipgloss.Height(body) > bodyH {
		body = strings.Join(strings.Split(body, "\n")[:max(0, bodyH)], "\n")
	}
	body = lipgloss.NewStyle().Height(max(0, bodyH)).Render(body)
	return top + "\n" + body + "\n" + bottom
}

func (m *Model) topBar() string {
	tab := func(name string, on bool) string {
		if on {
			return m.s.Title.Render(name)
		}
		return m.s.Dim.Padding(0, 1).Render(name)
	}
	left := m.s.Bold.Render(" claude-budget ") + tab("dashboard", m.view == viewDash) + tab("history", m.view == viewHistory)
	right := m.s.Dim.Render(time.Now().Format("Mon 15:04:05") + " ")
	gap := max(1, m.w-lipgloss.Width(left)-lipgloss.Width(right))
	return left + strings.Repeat(" ", gap) + right
}

func (m *Model) bottomBar() string {
	if m.palette {
		var hints []string
		prefix := ""
		if f := strings.Fields(m.input.Value()); len(f) > 0 {
			prefix = f[0]
		}
		for _, c := range commands {
			if strings.HasPrefix(c.name, prefix) {
				hints = append(hints, m.s.Accent.Render(c.name)+" "+m.s.Dim.Render(c.desc))
			}
		}
		return m.s.Dim.Render(strings.Join(hints, "  ·  ")) + "\n" + m.input.View()
	}
	chip := func(k, d string) string {
		return lipgloss.NewStyle().Background(lipgloss.Color(m.s.C.Raised)).Foreground(lipgloss.Color(m.s.C.Silver)).Padding(0, 1).Render(k) + m.s.Dim.Render(" "+d)
	}
	hint := strings.Join([]string{chip("tab", "view"), chip("r", "reload"), chip(":", "cmd"), chip("F1", "help"), chip("q", "quit")}, "  ")
	left := m.s.Dim.Render(" " + m.note)
	if m.err != nil {
		left = m.s.Danger.Render(" " + m.err.Error())
	}
	gap := max(1, m.w-lipgloss.Width(left)-lipgloss.Width(hint))
	return "\n" + left + strings.Repeat(" ", gap) + hint
}

func (m *Model) dash() string {
	gw := max(10, min(48, m.w-50))
	out := m.s.Summary(m.status, gw)
	// 24h sparkline, one cell per bucket, sized to the width.
	cells := max(12, min(96, m.w-16))
	step := 24 * time.Hour / time.Duration(cells)
	now := time.Now()
	rows := calc.Buckets(m.snaps, now.Add(-24*time.Hour), now, step)
	var vals []*float64
	for _, r := range rows {
		vals = append(vals, r.D7)
	}
	out += "\n\n" + m.s.Silver.Render("7d last 24h ") + m.s.Accent.Render(calc.Sparkline(vals))
	return out
}

func (m *Model) historyView() string {
	now := time.Now()
	step := calc.AutoStep(m.days)
	rows := calc.Buckets(m.snaps, now.Add(-time.Duration(m.days)*24*time.Hour), now, step)
	var table [][]string
	var vals []*float64
	pct := func(v *float64) string {
		if v == nil {
			return "—"
		}
		return fmt.Sprintf("%.0f%%", *v)
	}
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		if r.Samples == 0 {
			continue
		}
		d := "—"
		if r.Reset {
			d = "reset"
		} else if r.Delta != nil {
			d = fmt.Sprintf("%+.0f", *r.Delta)
		}
		table = append(table, []string{r.Start.Local().Format("Mon 15:04"), pct(r.H5), pct(r.D7), d})
	}
	for _, r := range rows {
		vals = append(vals, r.D7)
	}
	head := m.s.Header.Render(fmt.Sprintf("last %d day(s), %s buckets", m.days, calc.Dur(step))) + m.s.Dim.Render("  (+/- or :days N)") + "\n\n"
	if len(table) == 0 {
		return head + m.s.Dim.Render("no snapshots in range")
	}
	return head + m.s.Silver.Render("7d ") + m.s.Accent.Render(calc.Sparkline(vals)) + "\n\n" +
		m.s.Table([]string{"from", "5h", "7d", "Δ7d"}, table, map[int]bool{1: true, 2: true, 3: true})
}

func (m *Model) helpPanel() string {
	w := max(40, min(76, m.w-8))
	if m.helpTxt == "" || m.helpW != w {
		r, err := glamour.NewTermRenderer(glamour.WithStyles(helpStyle(m.s.C)), glamour.WithWordWrap(w-6))
		if err == nil {
			m.helpTxt, err = r.Render(helpMD)
		}
		if err != nil {
			m.helpTxt = helpMD
		}
		m.helpW = w
	}
	box := m.s.Box.Width(w).BorderForeground(lipgloss.Color(m.s.C.AccentText))
	return box.Render(strings.TrimSpace(m.helpTxt) + "\n\n" + m.s.Dim.Render("F1 or esc to close"))
}

// helpStyle is glamour's dark style recolored to the Szmelc palette (the
// stock one uses violet/pink headings, which the palette forbids).
func helpStyle(c config.Colors) gansi.StyleConfig {
	st := gstyles.DarkStyleConfig
	p := func(v string) *string { return &v }
	st.Heading.Color = p(c.AccentText)
	st.H1.Color, st.H1.BackgroundColor = p("#ffffff"), p(c.Accent)
	st.H6.Color = p(c.Silver)
	st.Link.Color, st.LinkText.Color = p(c.AccentText), p(c.Silver)
	st.Image.Color, st.ImageText.Color = p(c.AccentText), p(c.Silver)
	st.Code.Color, st.Code.BackgroundColor = p(c.AccentText), p(c.Raised)
	st.Strong.Color = p(c.Silver)
	return st
}
