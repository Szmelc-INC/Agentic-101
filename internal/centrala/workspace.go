// Package centrala manages "central" Claude Code sessions: one workspace
// directory per mission under a root (default ~/.centrala/ws), a shared base
// settings file, and session-scoped settings the agent may edit itself
// (see perm.go). Launching lives in launch.go, first-time setup in setup.go.
package centrala

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Workspace states written to MISSION.md.
const (
	StatusActive = "active"
	StatusDone   = "done"
)

// Root is the centrala home: base settings, CLAUDE.md, GOALS.md and ws/.
type Root string

// DefaultRoot is $CENTRALA_ROOT, else ~/.centrala.
func DefaultRoot() Root {
	if r := os.Getenv("CENTRALA_ROOT"); r != "" {
		return Abs(r)
	}
	home, _ := os.UserHomeDir()
	return Root(filepath.Join(home, ".centrala"))
}

// Abs makes a root absolute (workspace paths, --settings and the trust key
// must not depend on the cwd).
func Abs(p string) Root {
	if a, err := filepath.Abs(p); err == nil {
		return Root(a)
	}
	return Root(p)
}

func (r Root) Path() string         { return string(r) }
func (r Root) WSDir() string        { return filepath.Join(string(r), "ws") }
func (r Root) BaseSettings() string { return filepath.Join(string(r), "settings.json") }
func (r Root) ChangeLog() string    { return filepath.Join(string(r), "CHANGES.log") }
func (r Root) ConfigFile() string   { return filepath.Join(string(r), "config.json") }

// Workspace is one mission directory.
type Workspace struct {
	Name         string    `json:"name"`
	Path         string    `json:"path"`
	Status       string    `json:"status"`
	Created      time.Time `json:"created"`
	Finished     time.Time `json:"finished,omitzero"`
	LaunchedFrom string    `json:"launched_from,omitempty"`
	Mission      string    `json:"mission"`
}

// Slug is the name without the YYYYMMDD-HHMM- stamp.
func (w Workspace) Slug() string {
	if len(w.Name) > 14 && w.Name[8] == '-' && w.Name[13] == '-' {
		return w.Name[14:]
	}
	return w.Name
}

const stampLayout = "20060102-1504"
const timeLayout = "2006-01-02 15:04"

var (
	fmRe      = regexp.MustCompile(`(?s)^---\n(.*?)\n---\n(.*)$`)
	missionRe = regexp.MustCompile(`(?s)# Mission\n\n(.*?)(?:\n## |\z)`)
	wordRe    = regexp.MustCompile(`[a-z0-9]+`)
)

// fold maps common accented Latin letters to ascii (no x/text dependency).
var fold = strings.NewReplacer(
	"ą", "a", "ć", "c", "ę", "e", "ł", "l", "ń", "n", "ó", "o", "ś", "s", "ź", "z", "ż", "z",
	"Ą", "a", "Ć", "c", "Ę", "e", "Ł", "l", "Ń", "n", "Ó", "o", "Ś", "s", "Ź", "z", "Ż", "z",
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u", "ý", "y", "ÿ", "y", "ç", "c", "ñ", "n", "ß", "ss",
	"č", "c", "š", "s", "ž", "z", "ř", "r", "ě", "e", "ů", "u",
)

// Slugify turns free text into a short ascii slug ("session" if empty).
func Slugify(text string) string {
	var b strings.Builder
	for _, r := range fold.Replace(strings.ToLower(text)) {
		if r < unicode.MaxASCII {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	words := wordRe.FindAllString(b.String(), 5)
	s := strings.Join(words, "-")
	if len(s) > 32 {
		s = strings.TrimRight(s[:32], "-")
	}
	if s == "" {
		return "session"
	}
	return s
}

// Load reads one workspace directory.
func Load(dir string) (Workspace, error) {
	w := Workspace{Name: filepath.Base(dir), Path: dir, Status: "?"}
	raw, err := os.ReadFile(filepath.Join(dir, "MISSION.md"))
	if err != nil {
		return w, err
	}
	m := fmRe.FindStringSubmatch(string(raw))
	if m == nil {
		return w, nil
	}
	for _, line := range strings.Split(m[1], "\n") {
		k, v, _ := strings.Cut(line, ":")
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "status":
			w.Status = v
		case "created":
			w.Created, _ = time.ParseInLocation(timeLayout, v, time.Local)
		case "finished":
			w.Finished, _ = time.ParseInLocation(timeLayout, v, time.Local)
		case "launched_from":
			w.LaunchedFrom = v
		}
	}
	if mm := missionRe.FindStringSubmatch(m[2]); mm != nil {
		w.Mission = strings.TrimSpace(mm[1])
	}
	return w, nil
}

// List returns all workspaces, oldest first (names sort by stamp).
func (r Root) List() ([]Workspace, error) {
	ents, err := os.ReadDir(r.WSDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Workspace
	for _, e := range ents {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || strings.HasPrefix(e.Name(), "_") {
			continue
		}
		w, _ := Load(filepath.Join(r.WSDir(), e.Name()))
		out = append(out, w)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ErrNoWorkspace means a reference matched nothing.
var ErrNoWorkspace = errors.New("no such workspace (centrala ls)")

// Find resolves "-" (newest), an exact name, or a unique substring.
func (r Root) Find(ref string) (Workspace, error) {
	all, err := r.List()
	if err != nil {
		return Workspace{}, err
	}
	if len(all) == 0 {
		return Workspace{}, ErrNoWorkspace
	}
	if ref == "" || ref == "-" {
		return all[len(all)-1], nil
	}
	var hits []Workspace
	for _, w := range all {
		if w.Name == ref {
			return w, nil
		}
		if strings.Contains(w.Name, ref) {
			hits = append(hits, w)
		}
	}
	switch len(hits) {
	case 0:
		return Workspace{}, ErrNoWorkspace
	case 1:
		return hits[0], nil
	}
	names := make([]string, 0, len(hits))
	for _, h := range hits {
		names = append(names, h.Name)
	}
	return Workspace{}, fmt.Errorf("%q matches %d workspaces: %s", ref, len(hits), strings.Join(names, ", "))
}

// Current is the workspace this process runs in: $CENTRALA_WS, else the
// ws/<name> ancestor of cwd.
func (r Root) Current() (Workspace, bool) {
	if env := os.Getenv("CENTRALA_WS"); env != "" {
		if st, err := os.Stat(env); err == nil && st.IsDir() {
			w, _ := Load(env)
			return w, true
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return Workspace{}, false
	}
	wsdir, _ := filepath.Abs(r.WSDir())
	for p := cwd; p != "/" && p != "."; p = filepath.Dir(p) {
		if filepath.Dir(p) == wsdir {
			w, _ := Load(p)
			return w, true
		}
	}
	return Workspace{}, false
}

// Create makes a new workspace: MISSION.md, TASKS.md, logs/, and a
// session settings file seeded with CENTRALA_WS/CENTRALA_ROOT (so the
// variables reach Bash even when a background daemon starts the session).
func (r Root) Create(slug, mission, launchedFrom string, now time.Time) (Workspace, error) {
	slug = Slugify(slug)
	base := filepath.Join(r.WSDir(), now.Format(stampLayout)+"-"+slug)
	dir := base
	for n := 2; ; n++ {
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			break
		}
		dir = fmt.Sprintf("%s-%d", base, n)
	}
	for _, d := range []string{filepath.Join(dir, ".claude"), filepath.Join(dir, "logs")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return Workspace{}, err
		}
	}
	env := map[string]any{"env": map[string]string{"CENTRALA_WS": dir, "CENTRALA_ROOT": r.Path()}}
	js, _ := json.MarshalIndent(env, "", "  ")
	text := mission
	if strings.TrimSpace(text) == "" {
		text = "(given in chat)"
	}
	files := map[string]string{
		filepath.Join(dir, ".claude", "settings.local.json"): string(js) + "\n",
		filepath.Join(dir, "MISSION.md"): fmt.Sprintf("---\ncreated: %s\nstatus: %s\nlaunched_from: %s\n---\n# Mission\n\n%s\n\n## Outcome\n\n",
			now.Format(timeLayout), StatusActive, launchedFrom, strings.TrimSpace(text)),
		filepath.Join(dir, "TASKS.md"): "budget: (note the budget/plan here)\n\n" +
			"| id | task | runner | model | effort | deps | status | log |\n|---|---|---|---|---|---|---|---|\n",
	}
	for p, c := range files {
		if err := WriteAtomic(p, []byte(c)); err != nil {
			return Workspace{}, err
		}
	}
	return Load(dir)
}

// MarkDone sets status: done (+ finished) and appends note to the outcome.
func MarkDone(w Workspace, note string, now time.Time) error {
	p := filepath.Join(w.Path, "MISSION.md")
	raw, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	re := regexp.MustCompile(`(?m)^status: .*$`)
	txt := re.ReplaceAllLiteralString(string(raw), "status: "+StatusDone+"\nfinished: "+now.Format(timeLayout))
	if loc := re.FindStringIndex(string(raw)); loc == nil {
		return fmt.Errorf("%s has no status line", p)
	}
	if note = strings.TrimSpace(note); note != "" {
		txt = strings.TrimRight(txt, "\n") + "\n\n" + note + "\n"
	}
	return WriteAtomic(p, []byte(txt))
}

// WriteAtomic writes via a temp file + rename in the same directory.
func WriteAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if st, err := os.Stat(path); err == nil {
		_ = os.Chmod(tmp.Name(), st.Mode().Perm())
	} else {
		_ = os.Chmod(tmp.Name(), 0o644)
	}
	return os.Rename(tmp.Name(), path)
}
