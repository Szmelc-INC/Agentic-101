package tui

import (
	"os/exec"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	"github.com/Szmelc-INC/Agentic-101/internal/centrala"
)

// centralaScreen lists centrala workspaces; enter resumes one (the TUI
// suspends while claude runs), d marks it done.
type centralaScreen struct {
	env    Env
	root   centrala.Root
	filter string
	cursor int
	height int
	ws     []centrala.Workspace
	loaded bool
	flash  string
}

type centralaDoneMsg struct{ err error }

func (s *centralaScreen) Configure(e Env) { s.env = e }
func (s *centralaScreen) Title() string   { return "Centrala" }
func (s *centralaScreen) SetFilter(f string) {
	s.filter, s.cursor = f, 0
}

func (s *centralaScreen) Keys() []Key {
	return []Key{{"enter", "resume in claude"}, {"d", "mark done"}, {"↑/↓ j/k", "select"}}
}

func (s *centralaScreen) reload() {
	if s.root == "" {
		s.root = centrala.DefaultRoot()
	}
	all, _ := s.root.List()
	// newest first
	s.ws = s.ws[:0]
	for i := len(all) - 1; i >= 0; i-- {
		s.ws = append(s.ws, all[i])
	}
	s.loaded = true
}

func (s *centralaScreen) visible() []centrala.Workspace {
	var out []centrala.Workspace
	for _, w := range s.ws {
		if contains(s.filter, w.Name, w.Status, w.Mission) {
			out = append(out, w)
		}
	}
	return out
}

func (s *centralaScreen) Update(msg tea.Msg, _ *state.Report) (Screen, tea.Cmd) {
	if !s.loaded {
		s.reload()
	}
	switch msg := msg.(type) {
	case ReportMsg:
		s.reload()
	case centralaDoneMsg:
		s.reload()
		s.flash = ""
		if msg.err != nil {
			s.flash = "claude: " + msg.err.Error()
		}
	case tea.KeyMsg:
		vis := s.visible()
		switch msg.String() {
		case "up", "k":
			s.cursor = max(0, s.cursor-1)
		case "down", "j":
			s.cursor = min(max(0, len(vis)-1), s.cursor+1)
		case "home", "g":
			s.cursor = 0
		case "end", "G":
			s.cursor = max(0, len(vis)-1)
		case "d":
			if s.cursor < len(vis) {
				if err := centrala.MarkDone(vis[s.cursor], "", time.Now()); err != nil {
					s.flash = err.Error()
				} else {
					s.flash = vis[s.cursor].Name + " marked done"
				}
				s.reload()
			}
		case "enter":
			if s.cursor < len(vis) {
				return s, s.resume(vis[s.cursor])
			}
		}
	}
	return s, nil
}

func (s *centralaScreen) resume(w centrala.Workspace) tea.Cmd {
	cfg, err := s.root.LoadConfig()
	if err != nil {
		s.flash = err.Error()
		return nil
	}
	argv, err := s.root.Args(cfg, centrala.Launch{WS: w, Continue: true})
	if err != nil {
		s.flash = err.Error()
		return nil
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Env, c.Dir = s.root.Env(cfg, w), w.Path
	return tea.ExecProcess(c, func(err error) tea.Msg { return centralaDoneMsg{err} })
}

func (s *centralaScreen) View(_ *state.Report, w, h int) string {
	s.height = h
	st := s.env.St
	if !s.loaded {
		s.reload()
	}
	vis := s.visible()
	if len(vis) == 0 {
		if len(s.ws) == 0 {
			return st.Dim.Render("no centrala workspaces under " + s.root.WSDir() + " — start one: centrala \"mission\"")
		}
		return st.Dim.Render("no workspace matches the filter")
	}
	s.cursor = min(s.cursor, len(vis)-1)
	rows := make([][]string, len(vis))
	for i, ws := range vis {
		status := st.Dim.Render(ws.Status)
		if ws.Status == centrala.StatusActive {
			status = st.Accent.Render(ws.Status)
		}
		m, _, _ := strings.Cut(ws.Mission, "\n")
		rows[i] = []string{ws.Name, status, m}
	}
	lines := strings.Split(strings.TrimRight(st.Table([]string{"WORKSPACE", "STATUS", "MISSION"}, rows, nil), "\n"), "\n")
	head, body := lines[:2], lines[2:]
	preview := 6
	room := max(1, h-3-preview)
	top := 0
	if s.cursor >= room {
		top = s.cursor - room + 1
	}
	var b strings.Builder
	b.WriteString("  " + head[0] + "\n  " + head[1] + "\n")
	for i := top; i < min(len(body), top+room); i++ {
		mark := "  "
		if i == s.cursor {
			mark = st.Accent.Bold(true).Render("▸ ")
		}
		b.WriteString(mark + body[i] + "\n")
	}
	sel := vis[s.cursor]
	b.WriteString(st.Line.Render(strings.Repeat("─", max(1, w-2))) + "\n")
	b.WriteString(st.Dim.Render("from ") + sel.LaunchedFrom + st.Dim.Render("  ·  "+sel.Path) + "\n")
	b.WriteString(clip(sel.Mission, w, preview-3) + "\n")
	if s.flash != "" {
		b.WriteString(st.Silver.Render(s.flash) + "\n")
	}
	return clip(b.String(), w, h)
}

func init() {
	RegisterScreen(60, func() Screen { return &centralaScreen{} })
}
