// Package harness describes agent harnesses (Claude Code, ...) as a set of
// config files under $HOME, and walks the live copy of that set safely.
//
// Safety rules shared by snapshot and profile:
//   - only paths listed in Harness.Paths are ever captured, written or deleted;
//   - hard exclusions (secrets, big/volatile dirs) apply on every path segment
//     and cannot be turned off by a harness definition;
//   - symlinks are never followed inside a path: they are captured as links.
package harness

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Default is the harness used when a command omits it.
const Default = "claude-code"

// Harness is one agent harness and its config file set.
type Harness struct {
	Name    string
	Detect  func(home string) bool
	Paths   []string // config files/dirs relative to home; dirs end in "/"
	Exclude []string // extra glob patterns never captured (added to the hard list)

	Bin     string          // executable name on PATH ("" = none)
	Docs    string          // official documentation URL
	Install []InstallMethod // official install commands, preferred first
}

// InstallMethod is one documented way to install a harness. Command is run
// with `sh -c`; it never contains sudo. Needs names the executable it relies
// on (checked on PATH), "" when it needs nothing special.
type InstallMethod struct {
	ID      string // short name: npm, brew, curl, pip
	Command string
	Needs   string
}

// Home returns the home directory all paths are relative to (tests replace it).
var Home = os.UserHomeDir

// secretGlobs match any single path segment (case-insensitive).
var secretGlobs = []string{".credentials.json", "*credentials*", "*.key", ".env*"}

// volatileDirs match a run of path segments anywhere in the tree.
var volatileDirs = []string{"projects", "todos", "shell-snapshots", "statsig", "cache", "plugins/cache",
	"plugins/marketplaces", "history.jsonl", "ide", "jobs", "debug"}

// HardExclusions lists the non-overridable exclusions (for docs and --json).
func HardExclusions() []string {
	out := append([]string{}, secretGlobs...)
	for _, v := range volatileDirs {
		out = append(out, v+"/")
	}
	return out
}

var (
	mu       sync.Mutex
	registry = map[string]Harness{}
)

// Register adds a harness (call from init()).
func Register(h Harness) {
	mu.Lock()
	defer mu.Unlock()
	registry[h.Name] = h
}

// Names lists registered harnesses, sorted.
func Names() []string {
	mu.Lock()
	defer mu.Unlock()
	out := make([]string, 0, len(registry))
	for n := range registry {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Get returns the harness registered under name.
func Get(name string) (Harness, error) {
	mu.Lock()
	defer mu.Unlock()
	h, ok := registry[name]
	if !ok {
		return Harness{}, fmt.Errorf("unknown harness %q (known: %s)", name, strings.Join(namesLocked(), ", "))
	}
	return h, nil
}

func namesLocked() []string {
	out := make([]string, 0, len(registry))
	for n := range registry {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Excluded reports whether rel (slash path relative to home) must never be
// captured, written or deleted.
func (h Harness) Excluded(rel string) bool {
	segs := strings.Split(path.Clean(filepath.ToSlash(rel)), "/")
	for _, s := range segs {
		ls := strings.ToLower(s)
		for _, g := range secretGlobs {
			if ok, _ := path.Match(g, ls); ok {
				return true
			}
		}
	}
	for _, v := range volatileDirs {
		if hasRun(segs, strings.Split(v, "/")) {
			return true
		}
	}
	for _, g := range h.Exclude {
		if ok, _ := path.Match(g, rel); ok {
			return true
		}
		for _, s := range segs {
			if ok, _ := path.Match(g, s); ok {
				return true
			}
		}
	}
	return false
}

func hasRun(segs, run []string) bool {
	for i := 0; i+len(run) <= len(segs); i++ {
		match := true
		for j := range run {
			if segs[i+j] != run[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// Root returns the Paths entry (without trailing "/") that contains rel, or "".
func (h Harness) Root(rel string) string {
	rel = filepath.ToSlash(rel)
	for _, p := range h.Paths {
		if strings.HasSuffix(p, "/") {
			d := strings.TrimSuffix(p, "/")
			if rel == d || strings.HasPrefix(rel, d+"/") {
				return d
			}
		} else if rel == p {
			return p
		}
	}
	return ""
}

// InScope reports whether rel is a clean local path inside one of Paths and
// not excluded: the only paths snapshot/profile may write or delete.
func (h Harness) InScope(rel string) bool {
	if rel == "" || !filepath.IsLocal(filepath.FromSlash(rel)) || path.Clean(rel) != rel {
		return false
	}
	return h.Root(rel) != "" && !h.Excluded(rel)
}

// File is one live config file (regular file or symlink).
type File struct {
	Rel     string      `json:"path"` // slash path relative to home
	Abs     string      `json:"-"`
	Mode    fs.FileMode `json:"-"`
	Size    int64       `json:"size"`
	ModTime time.Time   `json:"modified"`
	Link    string      `json:"link,omitempty"` // symlink target (never followed)
}

// IsLink reports whether f is a symlink.
func (f File) IsLink() bool { return f.Mode&fs.ModeSymlink != 0 }

// Files walks the live config set under home: regular files and symlinks
// inside Paths, minus exclusions, sorted by path. Symlinks (files or dirs) are
// returned as links and never descended. Unreadable entries are errors, so a
// capture is never silently partial.
func (h Harness) Files(home string) ([]File, error) {
	var out []File
	seen := map[string]bool{}
	add := func(rel, abs string, fi fs.FileInfo) error {
		if seen[rel] {
			return nil
		}
		f := File{Rel: rel, Abs: abs, Mode: fi.Mode(), Size: fi.Size(), ModTime: fi.ModTime()}
		if f.IsLink() {
			t, err := os.Readlink(abs)
			if err != nil {
				return err
			}
			f.Link, f.Size = t, 0
		}
		seen[rel] = true
		out = append(out, f)
		return nil
	}
	for _, p := range h.Paths {
		isDir := strings.HasSuffix(p, "/")
		rel := strings.TrimSuffix(p, "/")
		if h.Excluded(rel) {
			continue
		}
		abs := filepath.Join(home, filepath.FromSlash(rel))
		fi, err := os.Lstat(abs)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		switch {
		case fi.Mode()&fs.ModeSymlink != 0 || fi.Mode().IsRegular():
			if err := add(rel, abs, fi); err != nil {
				return nil, err
			}
		case fi.IsDir() && isDir:
			err := filepath.WalkDir(abs, func(ap string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				sub, err := filepath.Rel(home, ap)
				if err != nil {
					return err
				}
				sub = filepath.ToSlash(sub)
				if h.Excluded(sub) {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if d.IsDir() {
					return nil
				}
				if d.Type()&fs.ModeSymlink == 0 && !d.Type().IsRegular() {
					return nil // sockets, fifos, devices: not config
				}
				info, err := os.Lstat(ap)
				if err != nil {
					return err
				}
				return add(sub, ap, info)
			})
			if err != nil {
				return nil, err
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out, nil
}

func init() {
	Register(Harness{
		Name:   "claude-code",
		Detect: DetectBy("claude", ".claude"),
		Bin:    "claude",
		Docs:   "https://code.claude.com/docs/en/setup",
		Install: []InstallMethod{
			{ID: "curl", Command: "curl -fsSL https://claude.ai/install.sh | bash", Needs: "curl"},
			{ID: "npm", Command: "npm install -g @anthropic-ai/claude-code@latest", Needs: "npm"},
			{ID: "brew", Command: "brew install --cask claude-code", Needs: "brew"},
		},
		Paths: []string{
			".claude/settings.json",
			".claude/CLAUDE.md",
			".claude/keybindings.json",
			".claude/rules/",
			".claude/agents/",
			".claude/commands/",
			".claude/skills/",
			".claude/output-styles/",
			".claude/plugins/installed_plugins.json",
			".claude/plugins/known_marketplaces.json",
		},
	})
}

// DetectBy builds a Detect func: true when any of the given paths (relative to
// home; a directory or a file) exists, or the executable bin is on PATH.
func DetectBy(bin string, rels ...string) func(home string) bool {
	return func(home string) bool {
		for _, r := range rels {
			if _, err := os.Stat(filepath.Join(home, filepath.FromSlash(r))); err == nil {
				return true
			}
		}
		if bin == "" {
			return false
		}
		_, err := exec.LookPath(bin)
		return err == nil
	}
}
