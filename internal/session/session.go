// Package session reads the `.sessions/` board files described in
// agents/session-files.md: GOALS.md, <id>/TASKS.md and <id>/logs/*.md.
// It is a read-only view; only the main session writes these files.
package session

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Dir is the board directory name under a project root.
const Dir = ".sessions"

// Task statuses (agents/session-files.md).
const (
	Todo    = "todo"
	Doing   = "doing"
	Done    = "done"
	Blocked = "blocked"
	Dropped = "dropped"
)

// Task is one row of a TASKS.md table.
type Task struct {
	ID     string `json:"id"`
	Task   string `json:"task"`
	Runner string `json:"runner,omitempty"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	Deps   string `json:"deps,omitempty"`
	Status string `json:"status"`
	Log    string `json:"log,omitempty"`
}

// Session is one `.sessions/<id>/` directory.
type Session struct {
	ID       string         `json:"id"`             // directory name, e.g. 20261225-1558-agentic
	Slug     string         `json:"slug,omitempty"` // part after <date>-<time>-
	Dir      string         `json:"dir"`
	Title    string         `json:"title,omitempty"`  // first "# " heading of TASKS.md
	Budget   []string       `json:"budget,omitempty"` // budget lines, oldest first
	Tasks    []Task         `json:"tasks"`
	Counts   map[string]int `json:"counts"`
	State    string         `json:"state"` // derived, see State
	Modified time.Time      `json:"modified"`
}

// Root returns the git toplevel containing dir, else dir itself.
func Root(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err == nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return s
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	return abs
}

// GoalsPath is the project's GOALS.md.
func GoalsPath(root string) string { return filepath.Join(root, Dir, "GOALS.md") }

// List returns every session under root/.sessions that has a TASKS.md,
// newest id first. A missing .sessions dir is not an error.
func List(root string) ([]Session, error) {
	ents, err := os.ReadDir(filepath.Join(root, Dir))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Session
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		s, err := Load(filepath.Join(root, Dir, e.Name()))
		if err != nil {
			continue // no TASKS.md or unreadable: not a session board
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

// Load reads one session directory.
func Load(dir string) (Session, error) {
	p := filepath.Join(dir, "TASKS.md")
	f, err := os.Open(p)
	if err != nil {
		return Session{}, err
	}
	defer f.Close()
	b, err := Parse(f)
	if err != nil {
		return Session{}, err
	}
	id := filepath.Base(dir)
	s := Session{ID: id, Slug: slug(id), Dir: dir, Title: b.Title, Budget: b.Budget, Tasks: b.Tasks}
	if fi, err := f.Stat(); err == nil {
		s.Modified = fi.ModTime()
	}
	s.Counts = Counts(s.Tasks)
	s.State = State(s.Counts)
	return s, nil
}

// slug strips a leading YYYYMMDD-HHMM- from id.
func slug(id string) string {
	parts := strings.SplitN(id, "-", 3)
	if len(parts) == 3 && len(parts[0]) == 8 && len(parts[1]) == 4 && digits(parts[0]+parts[1]) {
		return parts[2]
	}
	return ""
}

func digits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// Counts tallies tasks per status.
func Counts(tasks []Task) map[string]int {
	c := map[string]int{}
	for _, t := range tasks {
		c[t.Status]++
	}
	return c
}

// State derives a session state from its counts: doing if any task is
// doing; else blocked if any is blocked; else todo if any is todo; else done
// (also for an empty board with only done/dropped rows); "empty" without tasks.
func State(c map[string]int) string {
	total := 0
	for _, n := range c {
		total += n
	}
	switch {
	case total == 0:
		return "empty"
	case c[Doing] > 0:
		return Doing
	case c[Blocked] > 0:
		return Blocked
	case c[Todo] > 0:
		return Todo
	}
	return Done
}

// Board is the parsed content of a TASKS.md.
type Board struct {
	Title  string
	Budget []string
	Tasks  []Task
}

// Parse reads a TASKS.md: the "# " title, every line starting with
// "budget" (case-insensitive), and the first markdown table whose header has
// an "id" column. Columns map by header name, so order and extra columns do
// not matter. Unknown statuses are kept lowercased as written.
func Parse(r io.Reader) (Board, error) {
	var b Board
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	var cols []string // header names, lowercased; nil = not in the task table
	tableDone := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case b.Title == "" && strings.HasPrefix(line, "# "):
			b.Title = strings.TrimSpace(line[2:])
			continue
		case len(line) >= 6 && strings.EqualFold(line[:6], "budget"):
			b.Budget = append(b.Budget, line)
			continue
		}
		if !strings.HasPrefix(line, "|") {
			if cols != nil {
				cols, tableDone = nil, true
			}
			continue
		}
		cells := splitRow(line)
		if cols == nil {
			if tableDone || !hasID(cells) {
				continue
			}
			cols = make([]string, len(cells))
			for i, c := range cells {
				cols[i] = strings.ToLower(c)
			}
			continue
		}
		if isSep(cells) {
			continue
		}
		t := Task{}
		for i, c := range cells {
			if i >= len(cols) {
				break
			}
			switch cols[i] {
			case "id":
				t.ID = c
			case "task":
				t.Task = c
			case "runner":
				t.Runner = c
			case "model":
				t.Model = c
			case "effort":
				t.Effort = c
			case "deps":
				t.Deps = c
			case "status":
				t.Status = statusWord(c)
			case "log":
				t.Log = c
			}
		}
		if t.ID != "" {
			b.Tasks = append(b.Tasks, t)
		}
	}
	return b, sc.Err()
}

// statusWord is the first word of a status cell, lowercased, so notes after
// it ("done (PR #13)", "blocked: Q-0016") keep the row counted.
func statusWord(c string) string {
	f := strings.FieldsFunc(strings.ToLower(c), func(r rune) bool { return r == ' ' || r == '(' || r == ':' || r == ',' })
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// splitRow splits "| a | b \| c |" into trimmed cells, honoring \| escapes.
func splitRow(line string) []string {
	line = strings.TrimPrefix(line, "|")
	line = strings.TrimSuffix(line, "|")
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(line); i++ {
		if line[i] == '\\' && i+1 < len(line) && line[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if line[i] == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(line[i])
	}
	return append(cells, strings.TrimSpace(cur.String()))
}

func hasID(cells []string) bool {
	for _, c := range cells {
		if strings.EqualFold(c, "id") {
			return true
		}
	}
	return false
}

func isSep(cells []string) bool {
	for _, c := range cells {
		if strings.Trim(c, ":- ") != "" {
			return false
		}
	}
	return true
}
