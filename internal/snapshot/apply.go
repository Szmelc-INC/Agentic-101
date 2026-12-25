package snapshot

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
)

// Ops in an apply plan.
const (
	OpCreate = "create"
	OpUpdate = "update"
	OpDelete = "delete"
	OpSkip   = "skip" // entry outside the harness paths or excluded: never written
)

// Options for Restore / profile Use.
type Options struct {
	Exact  bool // also delete live files inside the harness paths that the source lacks
	DryRun bool // plan only: write nothing, create no snapshot
}

// Action is one planned or applied change.
type Action struct {
	Path   string `json:"path"`
	Op     string `json:"op"`
	Reason string `json:"reason,omitempty"`
}

// Result of an apply.
type Result struct {
	Harness   string   `json:"harness"`
	Source    string   `json:"source"` // snapshot:<id> | profile:<name>
	DryRun    bool     `json:"dry_run"`
	Exact     bool     `json:"exact"`
	Pre       string   `json:"pre_snapshot,omitempty"` // undo point taken before writing
	Actions   []Action `json:"actions"`
	Unchanged int      `json:"unchanged"`
}

// Changes counts create/update/delete actions.
func (r Result) Changes() int {
	n := 0
	for _, a := range r.Actions {
		if a.Op != OpSkip {
			n++
		}
	}
	return n
}

// UndoHint is the command that reverts an applied result.
func (r Result) UndoHint() string {
	if r.Pre == "" {
		return ""
	}
	return fmt.Sprintf("agentic snapshot restore %s %s --exact", r.Harness, r.Pre)
}

// Restore applies snapshot id of h to the live config (see Apply).
func Restore(h harness.Harness, id string, o Options) (Result, error) {
	s, err := Load(h, id)
	if err != nil {
		return Result{}, err
	}
	return Apply(h, s, o, "pre-restore", KindSnapshot+":"+s.ID)
}

type write struct {
	e    Entry
	abs  string
	data []byte
}

// Apply writes the stored set src over the live config of h.
//
// Phase 1 (no writes): verify every stored hash, validate every path against
// h (out-of-scope or excluded entries are skipped, never written), detect
// conflicts (a directory or a symlinked parent where a file must go) and
// plan. Unchanged files (same content/mode/link) are left alone.
//
// Phase 2 (only if there is something to change and not DryRun): snapshot
// the live config as preLabel (the undo point), then write each file
// atomically (temp file in the same dir + rename, mode from the manifest;
// symlinks are recreated, never written through) and, with Exact, remove
// live files inside the harness paths that src lacks (never directories,
// never excluded files).
func Apply(h harness.Harness, src Snapshot, o Options, preLabel, source string) (Result, error) {
	r := Result{Harness: h.Name, Source: source, DryRun: o.DryRun, Exact: o.Exact, Actions: []Action{}}
	if src.Harness != h.Name {
		return r, fmt.Errorf("%s belongs to harness %q, not %q", source, src.Harness, h.Name)
	}
	home, err := harness.Home()
	if err != nil {
		return r, err
	}
	var writes []write
	keep := map[string]bool{}
	for _, e := range src.Entries {
		if !h.InScope(e.Path) {
			r.Actions = append(r.Actions, Action{e.Path, OpSkip, "outside harness paths or excluded"})
			continue
		}
		keep[e.Path] = true
		w := write{e: e, abs: filepath.Join(home, filepath.FromSlash(e.Path))}
		if e.Link == "" {
			if w.data, err = os.ReadFile(src.FilePath(e.Path)); err != nil {
				return r, fmt.Errorf("%s: %w", source, err)
			}
			if HashBytes(w.data) != e.SHA256 {
				return r, fmt.Errorf("%s: stored %s is corrupt (sha256 mismatch); nothing was changed", source, e.Path)
			}
		}
		if err := checkParents(h, home, e.Path); err != nil {
			return r, fmt.Errorf("conflict: %w; nothing was changed", err)
		}
		op, why, err := planEntry(w)
		if err != nil {
			return r, fmt.Errorf("conflict: %w; nothing was changed", err)
		}
		if op == "" {
			r.Unchanged++
			continue
		}
		writes = append(writes, w)
		r.Actions = append(r.Actions, Action{Path: e.Path, Op: op, Reason: why})
	}
	var deletes []string
	if o.Exact {
		live, err := h.Files(home)
		if err != nil {
			return r, err
		}
		for _, f := range live {
			if !keep[f.Rel] && h.InScope(f.Rel) {
				deletes = append(deletes, f.Rel)
				r.Actions = append(r.Actions, Action{Path: f.Rel, Op: OpDelete})
			}
		}
	}
	sort.SliceStable(r.Actions, func(i, j int) bool { return r.Actions[i].Path < r.Actions[j].Path })
	if o.DryRun || r.Changes() == 0 {
		return r, nil
	}
	pre, err := Create(h, preLabel)
	if err != nil {
		return r, fmt.Errorf("undo snapshot failed, nothing was changed: %w", err)
	}
	r.Pre = pre.ID
	done := 0
	fail := func(p string, err error) (Result, error) {
		return r, fmt.Errorf("%s: %w (%d of %d changes applied; undo: %s)", p, err, done, r.Changes(), r.UndoHint())
	}
	for _, w := range writes {
		if err := MkdirPrivate(filepath.Dir(w.abs)); err != nil {
			return fail(w.e.Path, err)
		}
		if w.e.Link != "" {
			err = SymlinkAtomic(w.e.Link, w.abs)
		} else {
			err = WriteFileAtomic(w.abs, w.data, fs.FileMode(w.e.Mode))
		}
		if err != nil {
			return fail(w.e.Path, err)
		}
		done++
	}
	for _, rel := range deletes {
		abs := filepath.Join(home, filepath.FromSlash(rel))
		fi, err := os.Lstat(abs)
		if err == nil && (fi.Mode().IsRegular() || fi.Mode()&fs.ModeSymlink != 0) {
			err = os.Remove(abs)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fail(rel, err)
		}
		done++
	}
	return r, nil
}

// planEntry returns "" (unchanged), OpCreate or OpUpdate for one entry,
// plus a note when the update changes the kind of path (file <-> symlink).
func planEntry(w write) (string, string, error) {
	fi, err := os.Lstat(w.abs)
	if errors.Is(err, fs.ErrNotExist) {
		return OpCreate, "", nil
	}
	if err != nil {
		return "", "", err
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		if w.e.Link == "" {
			return OpUpdate, "replaces a symlink with a file (target untouched)", nil
		}
		if t, err := os.Readlink(w.abs); err == nil && t == w.e.Link {
			return "", "", nil
		}
		return OpUpdate, "repoints symlink", nil
	case fi.Mode().IsRegular():
		if w.e.Link != "" {
			return OpUpdate, "replaces a file with a symlink", nil
		}
		if fi.Mode().Perm() == fs.FileMode(w.e.Mode).Perm() && fi.Size() == w.e.Size {
			b, err := os.ReadFile(w.abs)
			if err != nil {
				return "", "", err
			}
			if HashBytes(b) == w.e.SHA256 {
				return "", "", nil
			}
		}
		return OpUpdate, "", nil
	case fi.IsDir():
		return "", "", fmt.Errorf("live %s is a directory", w.e.Path)
	}
	return "", "", fmt.Errorf("live %s is not a regular file", w.e.Path)
}

// checkParents refuses to write rel through a symlinked or non-directory
// parent inside its harness path (parents above the harness path, such as a
// symlinked ~/.claude, are the user's layout and are followed).
func checkParents(h harness.Harness, home, rel string) error {
	root := h.Root(rel)
	if root == "" || root == rel {
		return nil
	}
	p := root
	rest := strings.Split(strings.TrimPrefix(rel, root+"/"), "/")
	for i := 0; ; i++ {
		fi, err := os.Lstat(filepath.Join(home, filepath.FromSlash(p)))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("live %s is a symlink; refusing to write %s through it", p, rel)
		}
		if !fi.IsDir() {
			return fmt.Errorf("live %s is not a directory (needed for %s)", p, rel)
		}
		if i >= len(rest)-1 {
			return nil
		}
		p += "/" + rest[i]
	}
}

// WriteFileAtomic writes data to path via a temp file in the same dir,
// fsync, chmod mode and rename. A symlink at path is replaced, not followed.
func WriteFileAtomic(path string, data []byte, mode fs.FileMode) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".agentic-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Chmod(mode.Perm()); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SymlinkAtomic points path at target (creates a temp link + rename).
func SymlinkAtomic(target, path string) error {
	for i := 0; i < 10; i++ {
		f, err := os.CreateTemp(filepath.Dir(path), ".agentic-*.lnk")
		if err != nil {
			return err
		}
		tmp := f.Name()
		f.Close()
		os.Remove(tmp)
		if err := os.Symlink(target, tmp); err != nil {
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			os.Remove(tmp)
			return err
		}
		return nil
	}
	return fmt.Errorf("%s: could not create a temp symlink", path)
}
