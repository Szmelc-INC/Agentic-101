package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	"github.com/Szmelc-INC/Agentic-101/internal/harness"
	"github.com/Szmelc-INC/Agentic-101/internal/profile"
	"github.com/Szmelc-INC/Agentic-101/internal/snapshot"
)

func init() { RegisterScreen(30, func() Screen { return &profilesScreen{} }) }

// profRow is one stored profile of one harness.
type profRow struct {
	harness string
	name    string
	active  bool
	files   int
	created time.Time
}

// harnessRow is the per-harness summary shown under the table.
type harnessRow struct {
	name     string
	profiles int
	lastSnap time.Time // zero = no snapshot
	err      string
}

// profilesScreen is the Profiles tab: per detected harness, its stored
// profiles (active one marked), file counts and last snapshot age. `d` opens
// the diff against live in a scrollable pane; `u` only shows the CLI command
// (applying from the TUI is out of scope: it rewrites user config).
type profilesScreen struct {
	env    Env
	filter string
	cursor int
	height int

	loaded bool
	rows   []profRow
	harns  []harnessRow

	hint string // the CLI command shown by `u`

	diffTitle string // "" = list mode
	diffLines []string
	offset    int
}

func (p *profilesScreen) Configure(e Env) { p.env = e }
func (p *profilesScreen) Title() string   { return "Profiles" }
func (p *profilesScreen) SetFilter(f string) {
	p.filter = f
	p.cursor = 0
}

func (p *profilesScreen) Keys() []Key {
	if p.diffTitle != "" {
		return []Key{{"esc", "back"}, {"↑/↓ pgup/pgdn", "scroll"}}
	}
	return []Key{{"↑/↓ j/k", "select"}, {"d", "diff vs live"}, {"u", "show the `profile use` command"}}
}

// load reads profiles and snapshots from disk (never from View's hot path).
func (p *profilesScreen) load() {
	p.loaded = true
	p.rows, p.harns = nil, nil
	home, err := harness.Home()
	if err != nil {
		return
	}
	for _, n := range harness.Names() {
		h, _ := harness.Get(n)
		ps, perr := profile.List(h)
		if !(h.Detect != nil && h.Detect(home)) && len(ps) == 0 {
			continue
		}
		hr := harnessRow{name: n, profiles: len(ps)}
		if perr != nil {
			hr.err = perr.Error()
		}
		if ss, err := snapshot.List(h); err == nil && len(ss) > 0 {
			hr.lastSnap = ss[0].Time
		}
		p.harns = append(p.harns, hr)
		for _, pr := range ps {
			p.rows = append(p.rows, profRow{harness: n, name: pr.ID, active: pr.Active, files: len(pr.Entries), created: pr.Time})
		}
	}
}

func (p *profilesScreen) visible() []profRow {
	var out []profRow
	for _, r := range p.rows {
		if contains(p.filter, r.harness, r.name) {
			out = append(out, r)
		}
	}
	return out
}

func (p *profilesScreen) Update(msg tea.Msg, r *state.Report) (Screen, tea.Cmd) {
	switch msg := msg.(type) {
	case ReportMsg:
		p.load()
		p.cursor = min(p.cursor, max(0, len(p.visible())-1))
	case tea.KeyMsg:
		page := max(1, p.height-2)
		if p.diffTitle != "" {
			switch msg.String() {
			case "esc", "backspace", "h", "left":
				p.diffTitle, p.diffLines, p.offset = "", nil, 0
			case "up", "k":
				p.offset = max(0, p.offset-1)
			case "down", "j":
				p.offset++
			case "pgup", "ctrl+u":
				p.offset = max(0, p.offset-page)
			case "pgdown", "ctrl+d", " ":
				p.offset += page
			case "home", "g":
				p.offset = 0
			case "end", "G":
				p.offset = 1 << 30 // clamped in View
			}
			return p, nil
		}
		vis := p.visible()
		switch msg.String() {
		case "up", "k":
			p.cursor, p.hint = max(0, p.cursor-1), ""
		case "down", "j":
			p.cursor, p.hint = min(max(0, len(vis)-1), p.cursor+1), ""
		case "home", "g":
			p.cursor, p.hint = 0, ""
		case "end", "G":
			p.cursor, p.hint = max(0, len(vis)-1), ""
		case "esc":
			p.hint = ""
		case "d", "enter":
			if p.cursor < len(vis) {
				p.openDiff(vis[p.cursor])
			}
		case "u":
			if p.cursor < len(vis) {
				p.hint = UseCommand(vis[p.cursor].harness, vis[p.cursor].name)
			}
		}
	}
	return p, nil
}

// UseCommand is the exact CLI line that applies a profile (the TUI never does).
func UseCommand(harnessName, name string) string {
	c := "agentic profile use " + name
	if harnessName != harness.Default {
		c += " -H " + harnessName
	}
	return c
}

func (p *profilesScreen) openDiff(r profRow) {
	st := p.env.St
	p.offset = 0
	p.diffTitle = r.harness + "/" + r.name
	h, err := harness.Get(r.harness)
	if err == nil {
		var d snapshot.DiffResult
		if d, err = profile.Diff(h, r.name, snapshot.Live); err == nil {
			p.diffLines = strings.Split(strings.TrimRight(renderDiff(p.env, d), "\n"), "\n")
			return
		}
	}
	p.diffLines = []string{st.Danger.Render("diff failed: " + err.Error())}
}

func (p *profilesScreen) View(r *state.Report, w, h int) string {
	p.height = h
	st := p.env.St
	if !p.loaded {
		p.load()
	}
	if p.diffTitle != "" {
		room := max(1, h-2) // title + position line
		p.offset = max(0, min(p.offset, len(p.diffLines)-room))
		end := min(len(p.diffLines), p.offset+room)
		out := st.Header.Render("diff "+p.diffTitle) + st.Dim.Render(" -> live") + "\n" + strings.Join(p.diffLines[p.offset:end], "\n")
		out += strings.Repeat("\n", room-(end-p.offset))
		return clip(out+"\n"+st.Dim.Render(fmt.Sprintf("lines %d-%d/%d", p.offset+1, end, len(p.diffLines))), w, h)
	}
	var b strings.Builder
	if len(p.harns) == 0 {
		return st.Dim.Render("no harness detected and no profiles stored (agentic harness list)")
	}
	vis := p.visible()
	if len(vis) == 0 && p.filter != "" {
		return st.Dim.Render("no profile matches the filter")
	}
	if len(vis) > 0 {
		snap := map[string]string{}
		for _, hr := range p.harns {
			snap[hr.name] = agoSec(hr.lastSnap, r.At)
		}
		rows := make([][]string, len(vis))
		for i, pr := range vis {
			mark := ""
			if pr.active {
				mark = st.Accent.Bold(true).Render("*")
			}
			rows[i] = []string{mark, pr.harness, trunc(pr.name, 24), itoa(pr.files), ago(pr.created, r.At), snap[pr.harness]}
		}
		lines := strings.Split(strings.TrimRight(st.Table([]string{"", "HARNESS", "PROFILE", "FILES", "CREATED", "LAST SNAPSHOT"}, rows,
			map[int]bool{3: true}), "\n"), "\n")
		head, body := lines[:2], lines[2:]
		room := max(1, h-len(p.harns)-6)
		top := 0
		if p.cursor >= room {
			top = p.cursor - room + 1
		}
		b.WriteString("  " + head[0] + "\n  " + head[1] + "\n")
		for i := top; i < min(len(body), top+room); i++ {
			mark := "  "
			if i == p.cursor {
				mark = st.Accent.Bold(true).Render("▸ ")
			}
			b.WriteString(mark + body[i] + "\n")
		}
		b.WriteString(st.Dim.Render(fmt.Sprintf("  %d/%d   * = active", p.cursor+1, len(vis))) + "\n")
	}
	b.WriteString("\n")
	for _, hr := range p.harns {
		switch {
		case hr.err != "":
			b.WriteString(st.Danger.Render("  "+hr.name+": "+hr.err) + "\n")
		case hr.profiles == 0:
			b.WriteString(st.Dim.Render(fmt.Sprintf("  %s: no profiles yet (agentic profile new <name>%s)  last snapshot %s",
				hr.name, harnessFlag(hr.name), agoSec(hr.lastSnap, r.At))) + "\n")
		}
	}
	if p.hint != "" {
		b.WriteString("\n" + st.Header.Render("apply from a shell (the TUI never writes your config):") + "\n")
		b.WriteString("  " + st.Silver.Render(p.hint+" --dry-run") + st.Dim.Render("   preview") + "\n")
		b.WriteString("  " + st.Silver.Render(p.hint) + st.Dim.Render("   apply, snapshots first and prints the undo") + "\n")
	}
	return clip(b.String(), w, h)
}

func harnessFlag(name string) string {
	if name == harness.Default {
		return ""
	}
	return " -H " + name
}

// renderDiff is the TUI copy of the CLI diff rendering (the cli package
// imports this one, so it cannot be shared from there).
func renderDiff(e Env, d snapshot.DiffResult) string {
	s := e.St
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s\n", s.Silver.Render(d.A), s.Dim.Render("->"), s.Silver.Render(d.B))
	for _, c := range d.Changes {
		switch c.Status {
		case snapshot.Added:
			fmt.Fprintf(&b, "  %s %s\n", s.Accent.Render("+"), c.Path)
		case snapshot.Removed:
			fmt.Fprintf(&b, "  %s %s\n", s.Danger.Render("-"), c.Path)
		default:
			fmt.Fprintf(&b, "  %s %s  %s\n", s.Silver.Render("~"), c.Path, s.Dim.Render(c.What))
		}
		if c.Note != "" {
			fmt.Fprintf(&b, "      %s\n", s.Dim.Render(c.Note))
		}
		for _, l := range strings.Split(strings.TrimRight(c.Diff, "\n"), "\n") {
			if l == "" {
				continue
			}
			switch {
			case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"), strings.HasPrefix(l, "@@"):
				l = s.Dim.Render(l)
			case strings.HasPrefix(l, "+"):
				l = s.Accent.Render(l)
			case strings.HasPrefix(l, "-"):
				l = s.Danger.Render(l)
			}
			fmt.Fprintf(&b, "      %s\n", l)
		}
	}
	add, rm, ch := d.Count()
	if add+rm+ch == 0 {
		fmt.Fprintf(&b, "  %s\n", s.Dim.Render(fmt.Sprintf("no differences (%d files)", d.Unchanged)))
	} else {
		fmt.Fprintf(&b, "%s\n", s.Dim.Render(fmt.Sprintf("%d added, %d removed, %d changed, %d unchanged", add, rm, ch, d.Unchanged)))
	}
	return b.String()
}
