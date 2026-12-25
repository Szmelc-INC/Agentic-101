// Package tui is the teleprompter strip: a small bubbletea program that
// follows a Claude Code transcript and shows one narration entry at a time.
package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	gstyles "github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/Szmelc-INC/Agentic-101/internal/config"
	"github.com/Szmelc-INC/Agentic-101/internal/tmux"
	"github.com/Szmelc-INC/Agentic-101/internal/transcript"
)

// Source says which transcript to follow.
type Source struct {
	Cwd     string    // working directory whose project folder is watched
	Session string    // explicit session id or path; wins over everything
	Wait    bool      // lock onto the first transcript written after Start
	Start   time.Time // used with Wait
	Follow  bool      // keep switching to the newest transcript
}

type mode int

const (
	modeMain mode = iota
	modeHelp
	modeList
	modePalette
)

const live = -1

type tickMsg time.Time

type styles struct {
	live, hold, pos, dim, accent, newer, danger, bar, text lipgloss.Style
}

func newStyles(c config.Colors) styles {
	return styles{
		live:   lipgloss.NewStyle().Background(lipgloss.Color(c.Live)).Foreground(lipgloss.Color("#000000")).Bold(true),
		hold:   lipgloss.NewStyle().Foreground(lipgloss.Color(c.Muted)).Bold(true),
		pos:    lipgloss.NewStyle().Foreground(lipgloss.Color(c.Muted)),
		dim:    lipgloss.NewStyle().Foreground(lipgloss.Color(c.Dim)),
		accent: lipgloss.NewStyle().Foreground(lipgloss.Color(c.Accent)),
		newer:  lipgloss.NewStyle().Foreground(lipgloss.Color(c.Accent)).Bold(true),
		danger: lipgloss.NewStyle().Foreground(lipgloss.Color(c.Danger)),
		bar:    lipgloss.NewStyle().Foreground(lipgloss.Color(c.Accent)),
		text:   lipgloss.NewStyle(),
	}
}

// Model is the bubbletea model.
type Model struct {
	cfg     config.Config
	src     Source
	opt     transcript.Options
	noColor bool

	tail    *transcript.Tail
	entries []transcript.Entry
	cursor  int
	lastErr string

	width, height int
	mode          mode
	vp            viewport.Model
	help          viewport.Model
	list          list.Model
	input         textinput.Model

	status     string
	statusTill time.Time

	pane        string // our tmux pane, "" outside tmux
	restoreRows int    // height to restore after an overlay/expand/collapse
	expanded    bool
	collapsed   bool
	cache       map[string]string
	shownID     int
	st          styles
}

// New builds the model.
func New(cfg config.Config, src Source, noColor bool) *Model {
	in := textinput.New()
	in.Prompt = ":"
	in.CharLimit = 200
	m := &Model{
		cfg:     cfg,
		src:     src,
		opt:     transcript.Options{Subagents: cfg.Subagents, Final: cfg.Final},
		noColor: noColor,
		cursor:  live,
		input:   in,
		pane:    tmux.Pane(),
		cache:   map[string]string{},
		st:      newStyles(cfg.Colors),
	}
	m.list = list.New(nil, list.NewDefaultDelegate(), 0, 0)
	m.list.Title = "Timeline"
	m.list.SetShowHelp(false)
	m.list.Styles.Title = lipgloss.NewStyle().Background(lipgloss.Color(cfg.Colors.Accent)).Foreground(lipgloss.Color("#ffffff")).Padding(0, 1)
	return m
}

// Run starts the program on the terminal.
func Run(cfg config.Config, src Source, noColor bool) error {
	p := tea.NewProgram(New(cfg, src, noColor), tea.WithAltScreen(), tea.WithMouseCellMotion())
	_, err := p.Run()
	return err
}

func (m *Model) tick() tea.Cmd {
	return tea.Tick(time.Duration(m.cfg.PollMS)*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.tick(), func() tea.Msg { return tickMsg(time.Now()) })
}

// ---------- transcript ----------

func (m *Model) pickSession() string {
	if m.src.Session != "" {
		p, err := transcript.Resolve(m.src.Session, m.src.Cwd)
		if err != nil {
			m.lastErr = "session not found: " + m.src.Session
			return ""
		}
		return p
	}
	list, err := transcript.ListSessions(transcript.ProjectDir(m.src.Cwd))
	if err != nil || len(list) == 0 {
		return ""
	}
	if m.src.Wait {
		for _, s := range list { // newest first
			if s.Modified.After(m.src.Start) {
				return s.Path
			}
		}
		return ""
	}
	return list[0].Path
}

func (m *Model) poll() {
	if m.tail == nil || m.src.Follow {
		if p := m.pickSession(); p != "" && (m.tail == nil || p != m.tail.Path) {
			m.tail = transcript.NewTail(p, m.opt)
			m.cursor = live
		}
	}
	if m.tail == nil {
		return
	}
	changed, err := m.tail.Poll()
	if err != nil {
		m.lastErr = err.Error()
		return
	}
	m.lastErr = ""
	if changed {
		m.entries = m.tail.P.Entries()
		m.refreshList()
	}
}

func (m *Model) reload() {
	if m.tail != nil {
		m.tail = transcript.NewTail(m.tail.Path, m.opt)
		m.entries = nil
		m.cursor = live
		m.poll()
	}
}

// ---------- navigation ----------

func (m *Model) index() int {
	if len(m.entries) == 0 {
		return -1
	}
	if m.cursor == live || m.cursor >= len(m.entries) {
		return len(m.entries) - 1
	}
	return m.cursor
}

func (m *Model) step(d int) {
	i := m.index()
	if i < 0 {
		return
	}
	i += d
	if i < 0 {
		i = 0
	}
	if i >= len(m.entries)-1 {
		if d > 0 {
			m.cursor = live
			return
		}
		i = len(m.entries) - 1
	}
	m.cursor = i
}

func (m *Model) jump(i int) {
	if i < 0 || len(m.entries) == 0 {
		return
	}
	if i >= len(m.entries)-1 {
		m.cursor = live
		return
	}
	m.cursor = i
}

func (m *Model) flash(s string) {
	m.status = s
	m.statusTill = time.Now().Add(3 * time.Second)
}

// ---------- tmux pane sizing ----------

// resize is a variable so tests can record calls instead of running tmux.
var resize = func(pane string, rows int) { _ = tmux.Resize(pane, rows) }

func (m *Model) baseRows() int { return m.cfg.Rows + 1 }

func (m *Model) growFor(rows int) {
	if m.pane == "" {
		return
	}
	if m.restoreRows == 0 {
		m.restoreRows = m.height
	}
	if wh := tmux.WindowHeight(m.pane); wh > 0 && rows > wh-4 {
		rows = wh - 4
	}
	if rows > m.height {
		resize(m.pane, rows)
	}
}

func (m *Model) restore() {
	// restoreRows is whatever height the pane had before the overlay grew it,
	// collapsed (1) or expanded included, so restoring it is always right.
	if m.pane == "" || m.restoreRows == 0 {
		return
	}
	resize(m.pane, m.restoreRows)
	m.restoreRows = 0
}

func (m *Model) toggleExpand() {
	if m.pane == "" {
		m.flash("expand needs tmux")
		return
	}
	if m.expanded {
		m.expanded = false
		_ = tmux.Resize(m.pane, m.baseRows())
		m.restoreRows = 0
		return
	}
	m.collapsed = false
	m.expanded = true
	half := tmux.WindowHeight(m.pane) / 2
	if half < m.baseRows() {
		half = m.baseRows()
	}
	_ = tmux.Resize(m.pane, half)
}

func (m *Model) toggleCollapse() {
	if m.pane == "" {
		m.flash("collapse needs tmux")
		return
	}
	m.expanded = false
	if m.collapsed {
		m.collapsed = false
		_ = tmux.Resize(m.pane, m.baseRows())
		return
	}
	m.collapsed = true
	_ = tmux.Resize(m.pane, 1)
}

// ---------- update ----------

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tickMsg:
		m.poll()
		return m, m.tick()
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
		return m, nil
	case tea.MouseMsg:
		if m.mode == modeMain && msg.Action == tea.MouseActionPress {
			switch msg.Button {
			case tea.MouseButtonWheelUp:
				m.step(-1)
			case tea.MouseButtonWheelDown:
				m.step(1)
			}
		}
		if m.mode == modeHelp {
			var cmd tea.Cmd
			m.help, cmd = m.help.Update(msg)
			return m, cmd
		}
		return m, nil
	case tea.KeyMsg:
		switch m.mode {
		case modeHelp:
			return m.updateHelp(msg)
		case modeList:
			return m.updateList(msg)
		case modePalette:
			return m.updatePalette(msg)
		}
		return m.updateMain(msg)
	}
	return m, nil
}

func (m *Model) updateMain(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "k", "up", "left", "h":
		m.step(-1)
	case "j", "down", "right":
		m.step(1)
	case "g", "end":
		m.cursor = live
	case "home", "0":
		m.jump(0)
	case "pgup", "ctrl+u", "b":
		m.vp.HalfPageUp()
	case "pgdown", "ctrl+d", " ":
		m.vp.HalfPageDown()
	case "e":
		m.toggleExpand()
	case "z":
		m.toggleCollapse()
	case "tab", "t":
		m.openList()
	case "?":
		m.openHelp()
	case ":":
		m.mode = modePalette
		m.input.SetValue("")
		m.input.Focus()
		m.growFor(4)
		return m, textinput.Blink
	}
	return m, nil
}

// ---------- list overlay ----------

type item struct{ e transcript.Entry }

func (i item) Title() string {
	s := fmt.Sprintf("#%d %s", i.e.ID, clock(i.e.Time))
	if len(i.e.Tools) > 0 {
		s += " → " + toolsLabel(i.e.Tools, 4)
	}
	if i.e.Final {
		s += " · answer"
	}
	return s
}
func (i item) Description() string { return firstLine(i.e.Text) }
func (i item) FilterValue() string { return i.e.Text + " " + strings.Join(i.e.Tools, " ") }

func (m *Model) refreshList() {
	items := make([]list.Item, len(m.entries))
	for i, e := range m.entries {
		items[i] = item{e}
	}
	m.list.SetItems(items)
}

func (m *Model) openList() {
	m.mode = modeList
	m.growFor(20)
	m.refreshList()
	if i := m.index(); i >= 0 {
		m.list.Select(i)
	}
	m.layout()
}

func (m *Model) updateList(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.list.FilterState() != list.Filtering {
		switch k.String() {
		case "esc", "q", "tab", "t":
			m.mode = modeMain
			m.restore()
			return m, nil
		case "enter":
			if it, ok := m.list.SelectedItem().(item); ok {
				m.jump(it.e.ID - 1)
			}
			m.mode = modeMain
			m.restore()
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(k)
	return m, cmd
}

// ---------- help overlay ----------

const helpText = `# ctp — Claude teleprompter

Follows the Claude Code session and shows its narration one entry at a time.
**LIVE** follows the newest entry; stepping back switches to **HOLD**, where new
entries no longer move the view and *+N newer* counts what you have not read.

| key | action |
| --- | --- |
| ` + "`k` `↑` wheel up" + ` | older entry |
| ` + "`j` `↓` wheel down" + ` | newer entry (the newest re-arms LIVE) |
| ` + "`g` `End`" + ` | back to LIVE |
| ` + "`0` `Home`" + ` | oldest entry |
| ` + "`PgUp` `PgDn` `Space` `b`" + ` | scroll a long entry |
| ` + "`e`" + ` | expand the pane to half the window, again to shrink |
| ` + "`z`" + ` | collapse the pane to one line, again to restore |
| ` + "`t` `Tab`" + ` | timeline list (` + "`/`" + ` filters, Enter jumps) |
| ` + "`:`" + ` | command palette |
| ` + "`?`" + ` | this help |
| ` + "`q`" + ` | quit |

From the Claude pane (installed by ` + "`ctp split`" + `, configurable):
` + "`Ctrl+↑`" + ` older · ` + "`Ctrl+↓`" + ` newer · ` + "`Alt+g`" + ` live · ` + "`Alt+z`" + ` collapse.

## Palette commands

` + "`live` `first` `goto N` (or just `N`) `export [file.md]` `subagents [on|off]` `final [on|off]` `rows N` `session ID` `reload` `help` `quit`"

func (m *Model) openHelp() {
	m.mode = modeHelp
	m.growFor(24)
	m.layout()
	m.help.SetContent(m.renderMarkdown("help", helpText, m.width))
	m.help.GotoTop()
}

func (m *Model) updateHelp(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc", "q", "?", "enter":
		m.mode = modeMain
		m.restore()
		return m, nil
	}
	var cmd tea.Cmd
	m.help, cmd = m.help.Update(k)
	return m, cmd
}

// ---------- palette ----------

var commands = []string{"live", "first", "goto", "export", "subagents", "final", "rows", "session", "reload", "help", "quit"}

func (m *Model) updatePalette(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc":
		m.mode = modeMain
		m.input.Blur()
		m.restore()
		return m, nil
	case "tab":
		v := m.input.Value()
		for _, c := range commands {
			if v != "" && strings.HasPrefix(c, v) {
				m.input.SetValue(c + " ")
				m.input.CursorEnd()
				break
			}
		}
		return m, nil
	case "enter":
		line := strings.TrimSpace(m.input.Value())
		m.mode = modeMain
		m.input.Blur()
		m.restore()
		return m, m.exec(line)
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(k)
	return m, cmd
}

func onOff(arg string, cur bool) bool {
	switch arg {
	case "on", "true", "1", "yes":
		return true
	case "off", "false", "0", "no":
		return false
	}
	return !cur
}

func (m *Model) exec(line string) tea.Cmd {
	f := strings.Fields(line)
	if len(f) == 0 {
		return nil
	}
	arg := ""
	if len(f) > 1 {
		arg = f[1]
	}
	if n, err := strconv.Atoi(f[0]); err == nil {
		m.jump(n - 1)
		return nil
	}
	switch f[0] {
	case "q", "quit", "exit":
		return tea.Quit
	case "live", "g":
		m.cursor = live
	case "first":
		m.jump(0)
	case "goto":
		if n, err := strconv.Atoi(arg); err == nil {
			m.jump(n - 1)
		}
	case "help", "?":
		m.openHelp()
	case "reload":
		m.reload()
		m.flash("reloaded")
	case "subagents":
		m.opt.Subagents = onOff(arg, m.opt.Subagents)
		m.reload()
		m.flash(fmt.Sprintf("subagents %v", m.opt.Subagents))
	case "final":
		m.opt.Final = onOff(arg, m.opt.Final)
		m.reload()
		m.flash(fmt.Sprintf("final answers %v", m.opt.Final))
	case "rows":
		if n, err := strconv.Atoi(arg); err == nil && n > 0 && n < 40 {
			m.cfg.Rows = n
			if m.pane != "" {
				_ = tmux.Resize(m.pane, m.baseRows())
			}
		}
	case "session":
		m.src.Session, m.src.Wait, m.src.Follow = arg, false, false
		m.tail = nil
		m.entries = nil
		m.poll()
	case "export":
		path := arg
		if path == "" {
			path = "ctp-" + time.Now().Format("2006-01-02_15-04-05") + ".md"
		}
		if err := os.WriteFile(path, []byte(Markdown(m.entries)), 0o644); err != nil {
			m.flash("export failed: " + err.Error())
		} else {
			abs, _ := filepath.Abs(path)
			m.flash(fmt.Sprintf("%d entries → %s", len(m.entries), abs))
		}
	default:
		m.flash("unknown command: " + f[0])
	}
	return nil
}

// Markdown renders entries as a markdown document.
func Markdown(es []transcript.Entry) string {
	var b strings.Builder
	b.WriteString("# Claude narration\n\n")
	for _, e := range es {
		fmt.Fprintf(&b, "## #%d %s", e.ID, clock(e.Time))
		if len(e.Tools) > 0 {
			b.WriteString(" → " + strings.Join(e.Tools, ", "))
		}
		if e.Final {
			b.WriteString(" (answer)")
		}
		b.WriteString("\n\n" + e.Text + "\n\n")
	}
	return b.String()
}

// ---------- rendering ----------

func (m *Model) layout() {
	w, h := m.width, m.height
	if w < 1 {
		w = 80
	}
	body := h - 1
	if m.mode == modePalette {
		body--
	}
	if body < 0 {
		body = 0
	}
	m.vp.Width, m.vp.Height = w-1, body
	m.help.Width, m.help.Height = w, h
	m.list.SetSize(w, h)
	m.shownID = -1 // force a content refresh
}

func (m *Model) renderMarkdown(key, text string, width int) string {
	if width < 10 {
		width = 10
	}
	ck := fmt.Sprintf("%s|%d|%v", key, width, m.noColor)
	if s, ok := m.cache[ck]; ok {
		return s
	}
	out := text
	if m.cfg.Markdown {
		style := gstyles.DarkStyleConfig
		if m.noColor {
			style = gstyles.NoTTYStyleConfig
		}
		zero := uint(0)
		style.Document.Margin = &zero
		style.Document.BlockPrefix = ""
		style.Document.BlockSuffix = ""
		style.CodeBlock.Margin = &zero
		if r, err := glamour.NewTermRenderer(glamour.WithStyles(style), glamour.WithWordWrap(width)); err == nil {
			if s, err := r.Render(text); err == nil {
				out = s
			}
		}
	} else {
		out = lipgloss.NewStyle().Width(width).Render(text)
	}
	lines := strings.Split(strings.Trim(out, "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	// Drop blank lines glamour leaves at the edges.
	for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[0])) == "" {
		lines = lines[1:]
	}
	s := strings.Join(lines, "\n")
	m.cache[ck] = s
	return s
}

func (m *Model) header(e *transcript.Entry, i int) string {
	var parts []string
	if m.cursor == live {
		parts = append(parts, m.st.live.Render(" LIVE "))
	} else {
		parts = append(parts, m.st.hold.Render("⏸ HOLD"))
	}
	parts = append(parts, m.st.pos.Render(fmt.Sprintf("%d/%d", i+1, len(m.entries))))
	if e != nil {
		if c := clock(e.Time); c != "" {
			parts = append(parts, m.st.dim.Render(c))
		}
		if e.Final {
			parts = append(parts, m.st.dim.Render("answer"))
		}
		if e.Subagent {
			parts = append(parts, m.st.dim.Render("agent"))
		}
		if len(e.Tools) > 0 {
			parts = append(parts, m.st.accent.Render("→ "+toolsLabel(e.Tools, 3)))
		}
	}
	if m.cursor != live && i >= 0 {
		if n := len(m.entries) - 1 - i; n > 0 {
			parts = append(parts, m.st.newer.Render(fmt.Sprintf("+%d newer", n)))
		}
	}
	if m.vp.TotalLineCount() > m.vp.Height && m.vp.Height > 0 {
		parts = append(parts, m.st.dim.Render(fmt.Sprintf("↕%d%%", int(m.vp.ScrollPercent()*100))))
	}
	left := strings.Join(parts, " ")
	right := m.st.dim.Render("? help")
	if time.Now().Before(m.statusTill) {
		right = m.st.accent.Render(m.status)
	} else if m.lastErr != "" {
		right = m.st.danger.Render(m.lastErr)
	}
	// One spare column: some terminals wrap a line that fills the last cell.
	gap := m.width - 1 - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return ansi.Truncate(left+" "+right, m.width-1, "…")
	}
	return left + strings.Repeat(" ", gap) + right
}

// View implements tea.Model.
func (m *Model) View() string {
	if m.width == 0 {
		return ""
	}
	switch m.mode {
	case modeHelp:
		return m.help.View()
	case modeList:
		return m.list.View()
	}
	i := m.index()
	var e *transcript.Entry
	if i >= 0 {
		e = &m.entries[i]
	}
	// Body content changes only when the shown entry does.
	id := 0
	if e != nil {
		id = e.ID
	}
	if id != m.shownID {
		m.shownID = id
		var body string
		switch {
		case e != nil:
			body = m.renderMarkdown(fmt.Sprintf("e%d|%s", e.ID, e.Text), e.Text, m.vp.Width-1)
		case m.tail == nil:
			body = m.st.dim.Render("waiting for a Claude session in " + transcript.ProjectDir(m.src.Cwd) + " …")
		default:
			body = m.st.dim.Render("no narration yet — it appears here as Claude works")
		}
		m.vp.SetContent(body)
		m.vp.GotoTop()
	}
	head := m.header(e, i)
	if m.height <= 1 {
		if e != nil {
			head = ansi.Truncate(head+" "+m.st.bar.Render("▍")+firstLine(e.Text), m.width, "…")
		}
		return head
	}
	lines := strings.Split(m.vp.View(), "\n")
	for n, l := range lines {
		lines[n] = m.st.bar.Render("▍") + l
	}
	out := head + "\n" + strings.Join(lines, "\n")
	if m.mode == modePalette {
		hint := m.st.dim.Render("  " + strings.Join(commands, " "))
		out += "\n" + ansi.Truncate(m.input.View()+hint, m.width, "…")
	}
	return out
}

// ---------- helpers ----------

func clock(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("15:04:05")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

func toolsLabel(tools []string, max int) string {
	seen := map[string]bool{}
	var uniq []string
	for _, t := range tools {
		if !seen[t] {
			seen[t] = true
			uniq = append(uniq, t)
		}
	}
	if len(uniq) > max {
		return strings.Join(uniq[:max], " · ") + fmt.Sprintf(" +%d", len(uniq)-max)
	}
	return strings.Join(uniq, " · ")
}
