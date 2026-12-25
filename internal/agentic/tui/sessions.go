package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	"github.com/Szmelc-INC/Agentic-101/internal/session"
)

// sessionsScreen: session table; enter opens the board of the selected one.
type sessionsScreen struct {
	env    Env
	filter string
	cursor int // index into the filtered list
	height int // body height of the last View (page size)

	boardID string // "" = list mode
	offset  int    // board scroll
	cache   struct {
		key   string
		lines []string
	}
}

func (s *sessionsScreen) Configure(e Env) { s.env = e }
func (s *sessionsScreen) Title() string   { return "Sessions" }
func (s *sessionsScreen) SetFilter(f string) {
	s.filter = f
	s.cursor = 0
}

func (s *sessionsScreen) Keys() []Key {
	if s.boardID != "" {
		return []Key{{"esc", "back"}, {"↑/↓ pgup/pgdn", "scroll"}}
	}
	return []Key{{"enter", "open board"}, {"↑/↓ j/k", "select"}}
}

func (s *sessionsScreen) visible(r *state.Report) []session.Session {
	var out []session.Session
	for _, ss := range r.Sessions {
		if contains(s.filter, ss.ID, ss.Slug, ss.Title, ss.State) {
			out = append(out, ss)
		}
	}
	return out
}

func (s *sessionsScreen) Update(msg tea.Msg, r *state.Report) (Screen, tea.Cmd) {
	switch msg := msg.(type) {
	case ReportMsg:
		if n := len(s.visible(r)); s.cursor >= n {
			s.cursor = max(0, n-1)
		}
	case tea.KeyMsg:
		page := max(1, s.height-2)
		if s.boardID != "" {
			switch msg.String() {
			case "esc", "backspace", "h", "left":
				s.boardID, s.offset = "", 0
			case "up", "k":
				s.offset = max(0, s.offset-1)
			case "down", "j":
				s.offset++
			case "pgup", "ctrl+u":
				s.offset = max(0, s.offset-page)
			case "pgdown", "ctrl+d", " ":
				s.offset += page
			case "home", "g":
				s.offset = 0
			case "end", "G":
				s.offset = 1 << 30 // clamped in View
			}
			return s, nil
		}
		vis := s.visible(r)
		switch msg.String() {
		case "up", "k":
			s.cursor = max(0, s.cursor-1)
		case "down", "j":
			s.cursor = min(max(0, len(vis)-1), s.cursor+1)
		case "pgup":
			s.cursor = max(0, s.cursor-page)
		case "pgdown":
			s.cursor = min(max(0, len(vis)-1), s.cursor+page)
		case "home", "g":
			s.cursor = 0
		case "end", "G":
			s.cursor = max(0, len(vis)-1)
		case "enter", "right", "l":
			if s.cursor < len(vis) {
				s.boardID, s.offset = vis[s.cursor].ID, 0
			}
		}
	}
	return s, nil
}

func (s *sessionsScreen) View(r *state.Report, w, h int) string {
	s.height = h
	st := s.env.St
	if r.At.IsZero() {
		return st.Dim.Render("loading…")
	}
	if s.boardID != "" {
		for _, ss := range r.Sessions {
			if ss.ID == s.boardID {
				return s.boardView(r, ss, w, h)
			}
		}
		s.boardID = "" // vanished after a refresh
	}
	vis := s.visible(r)
	if len(vis) == 0 {
		if len(r.Sessions) == 0 {
			return st.Dim.Render("no sessions under " + r.Root + "/" + session.Dir)
		}
		return st.Dim.Render("no session matches the filter")
	}
	rows := make([][]string, len(vis))
	for i, ss := range vis {
		c := ss.Counts
		rows[i] = []string{ss.ID, trunc(ss.Slug, 18), stateStyle(s, ss.State), itoa(c[session.Todo]), itoa(c[session.Doing]),
			itoa(c[session.Blocked]), itoa(c[session.Done]), ago(ss.Modified, r.At)}
	}
	lines := strings.Split(strings.TrimRight(st.Table([]string{"ID", "SLUG", "STATE", "TODO", "DOING", "BLOCK", "DONE", "UPDATED"}, rows,
		map[int]bool{3: true, 4: true, 5: true, 6: true}), "\n"), "\n")
	head, body := lines[:2], lines[2:]
	room := max(1, h-3) // header 2 + position line
	top := 0
	if s.cursor >= room {
		top = s.cursor - room + 1
	}
	end := min(len(body), top+room)
	var b strings.Builder
	b.WriteString("  " + head[0] + "\n  " + head[1] + "\n")
	for i := top; i < end; i++ {
		mark := "  "
		if i == s.cursor {
			mark = st.Accent.Bold(true).Render("▸ ")
		}
		b.WriteString(mark + body[i] + "\n")
	}
	b.WriteString(st.Dim.Render(fmt.Sprintf("  %d/%d", s.cursor+1, len(vis))))
	return b.String()
}

func stateStyle(s *sessionsScreen, v string) string {
	st := s.env.St
	switch v {
	case session.Doing:
		return st.Accent.Bold(true).Render(v)
	case session.Blocked:
		return st.Danger.Render(v)
	case session.Done, "empty":
		return st.Dim.Render(v)
	}
	return st.Silver.Render(v)
}

func trunc(s string, n int) string { return ansi.Truncate(s, n, "…") }

// boardView renders TASKS + GOALS + log tails of one session, scrolled.
func (s *sessionsScreen) boardView(r *state.Report, ss session.Session, w, h int) string {
	key := fmt.Sprintf("%s|%d|%d", ss.ID, w, r.At.UnixNano())
	if s.cache.key != key {
		s.cache.key, s.cache.lines = key, strings.Split(s.boardContent(r, ss, w), "\n")
	}
	lines := s.cache.lines
	room := max(1, h-1)
	s.offset = max(0, min(s.offset, len(lines)-room))
	end := min(len(lines), s.offset+room)
	out := strings.Join(lines[s.offset:end], "\n")
	pos := s.env.St.Dim.Render(fmt.Sprintf("lines %d-%d/%d", s.offset+1, end, len(lines)))
	return out + strings.Repeat("\n", max(0, room-(end-s.offset))) + "\n" + pos
}

func (s *sessionsScreen) boardContent(r *state.Report, ss session.Session, w int) string {
	st := s.env.St
	var b strings.Builder
	title := ss.Title
	if title == "" {
		title = ss.ID
	}
	fmt.Fprintf(&b, "%s  %s  %s\n", st.Header.Render(title), stateStyle(s, ss.State), st.Dim.Render(ss.ID))
	for _, l := range ss.Budget {
		b.WriteString(st.Dim.Render("budget: "+l) + "\n")
	}
	b.WriteString("\n")
	if len(ss.Tasks) == 0 {
		b.WriteString(st.Dim.Render("no tasks") + "\n")
	} else {
		tw := max(16, w-46)
		rows := make([][]string, len(ss.Tasks))
		for i, t := range ss.Tasks {
			rows[i] = []string{t.ID, trunc(t.Task, tw), t.Runner, t.Model, t.Effort, taskState(s, t.Status)}
		}
		b.WriteString(st.Table([]string{"ID", "TASK", "RUNNER", "MODEL", "EFFORT", "STATUS"}, rows, nil))
	}
	b.WriteString("\n" + st.Header.Render("Goals") + st.Dim.Render("  "+session.Dir+"/GOALS.md") + "\n")
	if raw, err := os.ReadFile(session.GoalsPath(r.Root)); err == nil && strings.TrimSpace(string(raw)) != "" {
		b.WriteString(renderMD(string(raw), w-2, s.env.NoColor) + "\n")
	} else {
		b.WriteString(st.Dim.Render("no GOALS.md") + "\n")
	}
	b.WriteString("\n" + st.Header.Render("Logs") + "\n")
	logs, _ := filepath.Glob(filepath.Join(ss.Dir, "logs", "*.md"))
	sort.Strings(logs)
	if len(logs) == 0 {
		b.WriteString(st.Dim.Render("no logs/*.md") + "\n")
	}
	for _, p := range logs {
		b.WriteString(st.Accent.Render(strings.TrimSuffix(filepath.Base(p), ".md")) + "\n")
		for _, l := range tailLines(p, 3) {
			b.WriteString("  " + st.Dim.Render(l) + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func taskState(s *sessionsScreen, v string) string {
	switch v {
	case session.Doing:
		return s.env.St.Accent.Bold(true).Render(v)
	case session.Blocked:
		return s.env.St.Danger.Render(v)
	case session.Done:
		return s.env.St.Dim.Render(v)
	}
	return v
}
