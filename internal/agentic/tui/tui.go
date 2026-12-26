package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/ui"
)

// Options configure Run / New.
type Options struct {
	Root    string
	Refresh time.Duration // auto refresh interval (<=0 disables)
	St      ui.Styles
	NoColor bool
	// Tab opens on the screen with this title (case-insensitive; "" = first).
	Tab string
	// Gather loads a Report; default state.Gather on Root. Tests inject fakes.
	Gather func(ctx context.Context) state.Report
	// Now is the clock (default time.Now).
	Now func() time.Time
}

// Run starts the full-screen TUI and blocks until it quits.
func Run(o Options) error {
	_, err := tea.NewProgram(New(o), tea.WithAltScreen()).Run()
	return err
}

type reportMsg struct{ r state.Report }
type clockMsg time.Time

type mode int

const (
	modeNormal mode = iota
	modePalette
	modeFilter
)

// Model is the bubbletea model: tab bar, active screen, footer, overlays.
type Model struct {
	o       Options
	screens []Screen
	active  int
	w, h    int

	report  state.Report
	loading bool
	lastReq time.Time
	spin    spinner.Model

	mode   mode
	input  textinput.Model
	filter string
	flash  string
	flashE bool // flash is an error

	help     bool
	helpVP   viewport.Model
	quitting bool
}

// New builds the model (no I/O; Init starts the first load).
func New(o Options) Model {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Gather == nil {
		root := o.Root
		o.Gather = func(ctx context.Context) state.Report { return state.Gather(ctx, state.Options{Root: root}) }
	}
	sp := spinner.New(spinner.WithSpinner(spinner.MiniDot))
	sp.Style = o.St.Accent
	in := textinput.New()
	in.Prompt = ""
	m := Model{o: o, loading: true, lastReq: o.Now(), screens: buildScreens(Env{St: o.St, NoColor: o.NoColor}), spin: sp, input: in, helpVP: viewport.New(0, 0)}
	for i, s := range m.screens {
		if o.Tab != "" && strings.EqualFold(s.Title(), o.Tab) {
			m.active = i
		}
	}
	return m
}

// Init starts the first load, the spinner and the 1 s clock.
func (m Model) Init() tea.Cmd {
	return tea.Batch(m.fetchCmd(), m.spin.Tick, clockTick())
}

func clockTick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return clockMsg(t) })
}

func (m Model) fetchCmd() tea.Cmd {
	g := m.o.Gather
	return func() tea.Msg { return reportMsg{g(context.Background())} }
}

// startFetch marks loading and returns the load command (no-op if loading).
func (m *Model) startFetch() tea.Cmd {
	if m.loading {
		return nil
	}
	m.loading = true
	m.lastReq = m.o.Now()
	return tea.Batch(m.fetchCmd(), m.spin.Tick)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.helpVP.Width, m.helpVP.Height = max(10, m.w-4), max(3, m.h-4)
		if m.help {
			m.helpVP.SetContent(m.helpText())
		}
		return m, nil
	case reportMsg:
		m.loading = false
		m.report = msg.r
		var cmds []tea.Cmd
		for i, s := range m.screens {
			ns, c := s.Update(ReportMsg{}, &m.report)
			m.screens[i] = ns
			cmds = append(cmds, c)
		}
		return m, tea.Batch(cmds...)
	case clockMsg:
		cmds := []tea.Cmd{clockTick()}
		if m.o.Refresh > 0 && !m.loading && m.o.Now().Sub(m.lastReq) >= m.o.Refresh {
			cmds = append(cmds, m.startFetch())
		}
		c := tea.Batch(cmds...)
		return m, c
	case spinner.TickMsg:
		if !m.loading {
			return m, nil // stop ticking while idle; startFetch restarts it
		}
		var c tea.Cmd
		m.spin, c = m.spin.Update(msg)
		return m, c
	case tea.KeyMsg:
		return m.key(msg)
	}
	if a, ok := msg.(Addressed); ok {
		for i, s := range m.screens {
			if s.Title() == a.ScreenTitle() {
				ns, c := s.Update(msg, &m.report)
				m.screens[i] = ns
				return m, c
			}
		}
		return m, nil
	}
	// anything else goes to the active screen
	return m.toScreen(msg)
}

func (m Model) toScreen(msg tea.Msg) (Model, tea.Cmd) {
	if len(m.screens) == 0 {
		return m, nil
	}
	ns, c := m.screens[m.active].Update(msg, &m.report)
	m.screens[m.active] = ns
	return m, c
}

func (m Model) key(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	if k == "ctrl+c" {
		m.quitting = true
		return m, tea.Quit
	}
	if m.help {
		switch k {
		case "esc", "q", "?":
			m.help = false
		default:
			var c tea.Cmd
			m.helpVP, c = m.helpVP.Update(msg)
			return m, c
		}
		return m, nil
	}
	switch m.mode {
	case modePalette:
		return m.paletteKey(msg)
	case modeFilter:
		return m.filterKey(msg)
	}
	m.flash = ""
	switch k {
	case "q":
		m.quitting = true
		return m, tea.Quit
	case "tab":
		return m.goTab(m.active + 1), nil
	case "shift+tab":
		return m.goTab(m.active - 1), nil
	case "r":
		c := m.startFetch()
		return m, c
	case "?":
		m.help = true
		m.helpVP.Width, m.helpVP.Height = max(10, m.w-4), max(3, m.h-4)
		m.helpVP.SetContent(m.helpText())
		m.helpVP.GotoTop()
		return m, nil
	case ":":
		m.mode = modePalette
		m.input.Prompt = ":"
		m.input.SetValue("")
		return m, m.input.Focus()
	case "/":
		m.mode = modeFilter
		m.input.Prompt = "/"
		m.input.SetValue(m.filter)
		m.input.CursorEnd()
		return m, m.input.Focus()
	}
	if len(k) == 1 && k[0] >= '1' && k[0] <= '9' {
		if n := int(k[0] - '1'); n < len(m.screens) {
			return m.goTab(n), nil
		}
		return m, nil
	}
	return m.toScreen(msg)
}

// goTab switches tab (wrapping) and clears the filter.
func (m Model) goTab(i int) Model {
	n := len(m.screens)
	if n == 0 {
		return m
	}
	i = ((i % n) + n) % n
	if i != m.active {
		m.active = i
		m = m.setFilter("")
	}
	return m
}

func (m Model) setFilter(f string) Model {
	m.filter = f
	if fs, ok := m.screens[m.active].(Filterer); ok {
		fs.SetFilter(f)
	}
	return m
}

func (m Model) filterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		m.mode = modeNormal
		m.input.Blur()
		return m, nil
	case "esc":
		m.mode = modeNormal
		m.input.Blur()
		return m.setFilter(""), nil
	}
	var c tea.Cmd
	m.input, c = m.input.Update(msg)
	return m.setFilter(m.input.Value()), c
}

func (m Model) paletteKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.mode = modeNormal
		m.input.Blur()
		return m, nil
	case "enter":
		line := strings.TrimSpace(m.input.Value())
		m.mode = modeNormal
		m.input.Blur()
		return m.exec(line)
	case "tab":
		v, hint := m.complete(m.input.Value())
		m.input.SetValue(v)
		m.input.CursorEnd()
		m.flash, m.flashE = hint, false
		return m, nil
	}
	var c tea.Cmd
	m.input, c = m.input.Update(msg)
	return m, c
}

// commands lists palette words: fixed commands plus each tab title.
func (m Model) commands() []string {
	cs := []string{"status", "sessions", "goto", "refresh", "help", "quit"}
	seen := map[string]bool{}
	for _, c := range cs {
		seen[c] = true
	}
	for _, s := range m.screens {
		if t := strings.ToLower(s.Title()); !seen[t] {
			seen[t] = true
			cs = append(cs, t)
		}
	}
	return cs
}

// complete Tab-completes the first word: a unique match, else the longest
// common prefix plus the candidates as a hint.
func (m Model) complete(v string) (string, string) {
	if strings.Contains(strings.TrimLeft(v, " "), " ") {
		return v, ""
	}
	v = strings.TrimLeft(v, " ")
	var matches []string
	for _, c := range m.commands() {
		if strings.HasPrefix(c, strings.ToLower(v)) {
			matches = append(matches, c)
		}
	}
	switch len(matches) {
	case 0:
		return v, "no such command"
	case 1:
		return matches[0] + " ", ""
	}
	p := matches[0]
	for _, c := range matches[1:] {
		for !strings.HasPrefix(c, p) {
			p = p[:len(p)-1]
		}
	}
	return p, strings.Join(matches, "  ")
}

func (m Model) fail(s string) (tea.Model, tea.Cmd) {
	m.flash, m.flashE = s, true
	return m, nil
}

// exec runs one palette command line.
func (m Model) exec(line string) (tea.Model, tea.Cmd) {
	f := strings.Fields(line)
	if len(f) == 0 {
		return m, nil
	}
	cmd := strings.ToLower(f[0])
	switch cmd {
	case "quit", "q", "exit":
		m.quitting = true
		return m, tea.Quit
	case "refresh", "r":
		c := m.startFetch()
		return m, c
	case "help", "?":
		m.help = true
		m.helpVP.Width, m.helpVP.Height = max(10, m.w-4), max(3, m.h-4)
		m.helpVP.SetContent(m.helpText())
		m.helpVP.GotoTop()
		return m, nil
	case "goto", "go", "tab":
		if len(f) != 2 {
			return m.fail("usage: goto N")
		}
		n, err := strconv.Atoi(f[1])
		if err != nil || n < 1 || n > len(m.screens) {
			return m.fail(fmt.Sprintf("goto: tab 1..%d", len(m.screens)))
		}
		return m.goTab(n - 1), nil
	}
	for i, s := range m.screens {
		if strings.ToLower(s.Title()) == cmd {
			return m.goTab(i), nil
		}
	}
	return m.fail("unknown command: " + f[0])
}

func (m Model) helpText() string {
	var b strings.Builder
	b.WriteString("# agentic tui\n\nOne Report, many tabs. Data refreshes automatically and with `r`.\n\n## Global keys\n\n")
	for _, k := range coreKeys() {
		fmt.Fprintf(&b, "- `%s`  %s\n", k.Keys, k.Desc)
	}
	b.WriteString("\n## Commands (`:`)\n\n")
	b.WriteString("- `goto N`  open tab N\n- `refresh`, `help`, `quit`\n")
	var names []string
	for _, s := range m.screens {
		names = append(names, strings.ToLower(s.Title()))
	}
	b.WriteString("- tab names: `" + strings.Join(names, "`, `") + "`\n")
	b.WriteString("- `Tab` completes a command\n")
	if len(m.screens) > 0 {
		s := m.screens[m.active]
		fmt.Fprintf(&b, "\n## %s\n\n", s.Title())
		if ks := s.Keys(); len(ks) > 0 {
			for _, k := range ks {
				fmt.Fprintf(&b, "- `%s`  %s\n", k.Keys, k.Desc)
			}
		} else {
			b.WriteString("No tab-specific keys.\n")
		}
	}
	return renderMD(b.String(), m.w-6, m.o.NoColor)
}

func coreKeys() []Key {
	return []Key{
		{"tab / shift+tab", "next / previous tab"}, {"1-9", "jump to tab"}, {"/", "filter the tab"},
		{":", "command palette"}, {"r", "refresh now"}, {"?", "this help"}, {"q / ctrl+c", "quit"},
	}
}

func (m Model) View() string {
	if m.quitting || m.w == 0 || m.h < 4 {
		return ""
	}
	st := m.o.St
	if m.help {
		title := st.Title.Render("help") + st.Dim.Render("  esc closes, up/down scrolls")
		return title + "\n\n" + clip(m.helpVP.View(), m.w, m.h-3) + "\n" + st.Dim.Render("esc / ? / q close")
	}
	body := ""
	if len(m.screens) > 0 {
		body = m.screens[m.active].View(&m.report, m.w, m.h-3)
	}
	return m.tabBar() + "\n" + st.Line.Render(strings.Repeat("─", m.w)) + "\n" + clip(body, m.w, m.h-3) + "\n" + m.footer()
}

// tabs renders the tab labels; each level is narrower than the one before:
// 0 = padded, 1 = without brackets, 2 = only the active tab has a name.
func (m Model) tabs(level int) string {
	st := m.o.St
	var parts []string
	for i, s := range m.screens {
		label := fmt.Sprintf("[%d] %s", i+1, s.Title())
		switch {
		case i == m.active:
			parts = append(parts, st.Title.Render(label))
		case level == 0:
			parts = append(parts, st.Silver.Render(" "+label+" "))
		case level == 1:
			parts = append(parts, st.Silver.Render(fmt.Sprintf("%d %s", i+1, s.Title())))
		default:
			parts = append(parts, st.Silver.Render(fmt.Sprintf("[%d]", i+1)))
		}
	}
	return strings.Join(parts, " ")
}

func (m Model) tabBar() string {
	st := m.o.St
	var right string
	switch {
	case m.loading:
		right = m.spin.View() + st.Dim.Render(" refreshing…")
	case m.report.At.IsZero():
		right = st.Dim.Render("no data")
	default:
		right = st.Dim.Render("updated " + agoSec(m.report.At, m.o.Now()))
	}
	var left string
	for level := range 3 {
		left = m.tabs(level)
		if gap := m.w - lipgloss.Width(left) - lipgloss.Width(right); gap >= 1 {
			return left + strings.Repeat(" ", gap) + right
		}
	}
	return ansi.Truncate(left, m.w, "")
}

func (m Model) footer() string {
	st := m.o.St
	switch m.mode {
	case modePalette, modeFilter:
		return st.Accent.Bold(true).Render(m.input.Prompt) + m.input.View() + "  " + st.Dim.Render(m.flash)
	}
	if m.flash != "" {
		if m.flashE {
			return st.Danger.Render(m.flash)
		}
		return st.Dim.Render(m.flash)
	}
	var hints []string
	if len(m.screens) > 0 {
		for _, k := range m.screens[m.active].Keys() {
			hints = append(hints, st.Accent.Render(k.Keys)+" "+st.Dim.Render(k.Desc))
		}
	}
	for _, k := range []Key{{"q", "quit"}, {"tab", "next"}, {"/", "filter"}, {":", "cmd"}, {"r", "refresh"}, {"?", "help"}} {
		hints = append(hints, st.Accent.Render(k.Keys)+" "+st.Dim.Render(k.Desc))
	}
	line := strings.Join(hints, "   ")
	if m.filter != "" {
		line = st.Highlight.Render("filter: "+m.filter) + "  " + line
	}
	return ansi.Truncate(line, m.w, "…")
}
