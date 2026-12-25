package backup

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
	"github.com/Szmelc-INC/Agentic-101/internal/snapshot"
)

// RestoreOptions tune Restore.
type RestoreOptions struct {
	// Scopes filters the parts to restore: a full spec as stored
	// (harness:claude-code, sessions:/p, data) or a bare kind. Empty = all.
	Scopes []string
	// To extracts under To/<part prefix>/ instead of in place.
	To     string
	DryRun bool // plan only
	Exact  bool // also delete live files of the scope the backup lacks
}

// PartResult is the outcome for one scope.
type PartResult struct {
	Scope       string            `json:"scope"`
	Target      string            `json:"target"`
	Actions     []snapshot.Action `json:"actions"`
	Unchanged   int               `json:"unchanged"`
	PreSnapshot string            `json:"pre_snapshot,omitempty"` // harness undo point
	Undo        string            `json:"undo,omitempty"`
}

// RestoreResult is the outcome of Restore.
type RestoreResult struct {
	ID        string       `json:"id"`
	To        string       `json:"to,omitempty"`
	DryRun    bool         `json:"dry_run"`
	Exact     bool         `json:"exact"`
	PreBackup string       `json:"pre_backup,omitempty"` // undo point for sessions/data parts
	Parts     []PartResult `json:"parts"`
}

// Changes counts create/update/delete actions over all parts.
func (r RestoreResult) Changes() int {
	n := 0
	for _, p := range r.Parts {
		for _, a := range p.Actions {
			if a.Op != snapshot.OpSkip {
				n++
			}
		}
	}
	return n
}

type staged struct {
	rel  string
	abs  string // staged copy ("" for links)
	mode fs.FileMode
	link string
	sum  string
	size int64
}

// Restore writes backup id back.
//
// The archive is checksum-verified, then fully extracted into a private
// staging dir with every entry validated (see readArchive) and no write
// through a symlinked parent. Only then is anything outside the staging dir
// planned or written:
//   - harness parts in place go through snapshot.Apply (pre-restore snapshot,
//     atomic writes, InScope checks);
//   - sessions/data parts in place are planned first; if anything changes, a
//     pre-restore backup of those scopes is taken, then files are written
//     atomically;
//   - with To, every part is written under To/<prefix>/ (no undo point needed).
func Restore(id string, o RestoreOptions) (RestoreResult, error) {
	e, err := Get(id)
	if err != nil {
		return RestoreResult{}, err
	}
	r := RestoreResult{ID: e.ID, DryRun: o.DryRun, Exact: o.Exact, Parts: []PartResult{}}
	if o.To != "" {
		if r.To, err = filepath.Abs(o.To); err != nil {
			return r, err
		}
	}
	dir, err := Dir()
	if err != nil {
		return r, err
	}
	p, err := archivePath(dir, e)
	if err != nil {
		return r, err
	}
	if err := checkSum(p, e); err != nil {
		return r, fmt.Errorf("refusing to restore: %w", err)
	}
	stage, err := os.MkdirTemp(dir, ".restore-")
	if err != nil {
		return r, err
	}
	defer os.RemoveAll(stage)
	if err := os.Chmod(stage, 0o700); err != nil {
		return r, err
	}
	files := map[int][]staged{}
	m, err := readArchive(p, e, func(_ Manifest, pi int, rel string, h *tar.Header, rd io.Reader) error {
		st, err := stageEntry(filepath.Join(stage, fmt.Sprint(pi), "files"), rel, h, rd)
		if err != nil {
			return fmt.Errorf("rejected %q: %w", h.Name, err)
		}
		files[pi] = append(files[pi], st)
		return nil
	})
	if err != nil {
		return r, fmt.Errorf("%w; nothing was changed", err)
	}
	scopes, _ := m.scopes()
	sel, err := selectParts(m, scopes, o.Scopes)
	if err != nil {
		return r, err
	}

	type treeJob struct {
		ri     int
		scope  Scope
		base   string
		writes []staged
		dels   []string
	}
	type harnessJob struct {
		ri   int
		h    harness.Harness
		snap snapshot.Snapshot
	}
	var trees []treeJob
	var hjobs []harnessJob
	for _, pi := range sel {
		s, part := scopes[pi], m.Parts[pi]
		fs := files[pi]
		sort.Slice(fs, func(i, j int) bool { return fs[i].rel < fs[j].rel })
		pr := PartResult{Scope: part.Scope, Actions: []snapshot.Action{}}
		if s.Kind == KindHarness && r.To == "" {
			h, err := harness.Get(s.Arg)
			if err != nil {
				return r, err
			}
			snap := snapshot.Snapshot{Dir: filepath.Join(stage, fmt.Sprint(pi)), Manifest: snapshot.Manifest{
				Version: 1, Kind: snapshot.KindSnapshot, ID: "backup-" + e.ID, Harness: h.Name, Time: m.Time,
				Source: "backup:" + e.ID, Entries: []snapshot.Entry{}}}
			for _, f := range fs {
				snap.Entries = append(snap.Entries, snapshot.Entry{Path: f.rel, SHA256: f.sum, Size: f.size,
					Mode: snapshot.Mode(f.mode.Perm()), Link: f.link})
			}
			// Plan now so a conflict anywhere aborts before any part is written.
			plan, err := snapshot.Apply(h, snap, snapshot.Options{Exact: o.Exact, DryRun: true}, "", "backup:"+e.ID)
			if err != nil {
				return r, err
			}
			home, _ := harness.Home()
			pr.Target, pr.Actions, pr.Unchanged = home, plan.Actions, plan.Unchanged
			hjobs = append(hjobs, harnessJob{ri: len(r.Parts), h: h, snap: snap})
		} else {
			base, err := targetBase(s, part, r.To)
			if err != nil {
				return r, err
			}
			pr.Target = base
			acts, unch, writes, dels, err := planTree(s, base, fs, o.Exact)
			if err != nil {
				return r, fmt.Errorf("conflict: %w; nothing was changed", err)
			}
			pr.Actions, pr.Unchanged = acts, unch
			if len(writes)+len(dels) > 0 {
				trees = append(trees, treeJob{ri: len(r.Parts), scope: s, base: base, writes: writes, dels: dels})
			}
		}
		r.Parts = append(r.Parts, pr)
	}
	if o.DryRun {
		return r, nil
	}
	if r.To == "" {
		var pre []Scope
		for _, t := range trees {
			// A missing live tree (deleted .sessions/, fresh data dir) has
			// nothing to undo; backing it up would only fail.
			if src, err := source(t.scope); err == nil {
				if _, err := os.Lstat(src); err == nil {
					pre = append(pre, t.scope)
				}
			}
		}
		if len(pre) > 0 {
			pe, err := Run(pre, RunOptions{Label: "pre-restore"})
			if err != nil {
				return r, fmt.Errorf("undo backup failed, nothing was changed: %w", err)
			}
			r.PreBackup = pe.ID
		}
	}
	for _, t := range trees {
		if err := applyTree(t.base, t.writes, t.dels); err != nil {
			return r, fmt.Errorf("%s: %w%s", t.scope, err, undoSuffix(r))
		}
		if r.PreBackup != "" {
			r.Parts[t.ri].Undo = fmt.Sprintf("agentic backup restore %s --scope %s --exact", r.PreBackup, t.scope)
		}
	}
	for _, j := range hjobs {
		res, err := snapshot.Apply(j.h, j.snap, snapshot.Options{Exact: o.Exact}, "pre-restore", "backup:"+e.ID)
		r.Parts[j.ri].Actions, r.Parts[j.ri].Unchanged = res.Actions, res.Unchanged
		r.Parts[j.ri].PreSnapshot, r.Parts[j.ri].Undo = res.Pre, res.UndoHint()
		if err != nil {
			return r, fmt.Errorf("%s: %w%s", j.h.Name, err, undoSuffix(r))
		}
	}
	return r, nil
}

func undoSuffix(r RestoreResult) string {
	if r.PreBackup == "" {
		return ""
	}
	return fmt.Sprintf(" (undo point: backup %s)", r.PreBackup)
}

// selectParts returns the part indexes matching filter (all when empty).
func selectParts(m Manifest, scopes []Scope, filter []string) ([]int, error) {
	var out []int
	for i := range m.Parts {
		if len(filter) == 0 {
			out = append(out, i)
			continue
		}
		for _, f := range filter {
			if f == m.Parts[i].Scope || f == scopes[i].Kind || f == m.Parts[i].Prefix {
				out = append(out, i)
				break
			}
		}
	}
	if len(out) == 0 {
		var have []string
		for _, p := range m.Parts {
			have = append(have, p.Scope)
		}
		return nil, fmt.Errorf("backup has no scope %s (has: %s)", strings.Join(filter, ", "), strings.Join(have, ", "))
	}
	return out, nil
}

func targetBase(s Scope, p Part, to string) (string, error) {
	if to != "" {
		return filepath.Join(to, filepath.FromSlash(p.Prefix)), nil
	}
	return source(s)
}

// checkParents refuses rel under root when any existing parent below root
// is a symlink or not a directory (a write would land outside root).
func checkParents(root, rel string) error {
	segs := strings.Split(rel, "/")
	cur := root
	for _, s := range segs[:len(segs)-1] {
		cur = filepath.Join(cur, s)
		fi, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil // nothing below can exist either
		}
		if err != nil {
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: parent %s is a symlink", rel, cur)
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s: parent %s is not a directory", rel, cur)
		}
	}
	return nil
}

// stageEntry writes one validated archive entry under root (private dir),
// never through a symlink, never over an existing path.
func stageEntry(root, rel string, h *tar.Header, rd io.Reader) (staged, error) {
	if !cleanRel(rel) {
		return staged{}, errors.New("non-local path")
	}
	if err := checkParents(root, rel); err != nil {
		return staged{}, err
	}
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := snapshot.MkdirPrivate(filepath.Dir(abs)); err != nil {
		return staged{}, err
	}
	st := staged{rel: rel, mode: fs.FileMode(h.Mode).Perm()}
	if h.Typeflag == tar.TypeSymlink {
		if h.Linkname == "" {
			return staged{}, errors.New("symlink without target")
		}
		st.link = h.Linkname
		return st, os.Symlink(h.Linkname, abs)
	}
	f, err := os.OpenFile(abs, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return staged{}, err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), rd)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return staged{}, err
	}
	st.abs, st.sum, st.size = abs, hex.EncodeToString(sum.Sum(nil)), n
	return st, nil
}

// planTree diffs staged files against base: actions, unchanged count, the
// files to write and the live paths to delete (Exact). No writes.
func planTree(s Scope, base string, files []staged, exact bool) ([]snapshot.Action, int, []staged, []string, error) {
	acts := []snapshot.Action{}
	var writes []staged
	var dels []string
	unchanged := 0
	keep := map[string]bool{}
	for _, f := range files {
		keep[f.rel] = true
		if err := checkParents(base, f.rel); err != nil {
			return nil, 0, nil, nil, err
		}
		abs := filepath.Join(base, filepath.FromSlash(f.rel))
		fi, err := os.Lstat(abs)
		op := snapshot.OpUpdate
		switch {
		case errors.Is(err, fs.ErrNotExist):
			op = snapshot.OpCreate
		case err != nil:
			return nil, 0, nil, nil, err
		case fi.IsDir():
			return nil, 0, nil, nil, fmt.Errorf("%s: a directory is in the way", abs)
		case fi.Mode()&fs.ModeSymlink != 0:
			if t, _ := os.Readlink(abs); f.link != "" && t == f.link {
				op = ""
			}
		case fi.Mode().IsRegular() && f.link == "" && fi.Mode().Perm() == f.mode:
			if b, err := os.ReadFile(abs); err == nil && snapshot.HashBytes(b) == f.sum {
				op = ""
			}
		}
		if op == "" {
			unchanged++
			continue
		}
		writes = append(writes, f)
		acts = append(acts, snapshot.Action{Path: f.rel, Op: op})
	}
	if exact {
		err := filepath.WalkDir(base, func(ap string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) && ap == base {
				return filepath.SkipAll
			}
			if err != nil {
				return err
			}
			if ap == base {
				return nil
			}
			rel, err := filepath.Rel(base, ap)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if !inScope(s, rel) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() || keep[rel] {
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 || d.Type().IsRegular() {
				dels = append(dels, rel)
				acts = append(acts, snapshot.Action{Path: rel, Op: snapshot.OpDelete})
			}
			return nil
		})
		if err != nil {
			return nil, 0, nil, nil, err
		}
	}
	sort.SliceStable(acts, func(i, j int) bool { return acts[i].Path < acts[j].Path })
	return acts, unchanged, writes, dels, nil
}

// applyTree performs a plan: atomic writes (temp + rename), symlinks
// recreated (never written through), deletes of regular files and links only.
func applyTree(base string, writes []staged, dels []string) error {
	for _, f := range writes {
		if err := checkParents(base, f.rel); err != nil {
			return err
		}
		abs := filepath.Join(base, filepath.FromSlash(f.rel))
		if err := snapshot.MkdirPrivate(filepath.Dir(abs)); err != nil {
			return err
		}
		if f.link != "" {
			if err := snapshot.SymlinkAtomic(f.link, abs); err != nil {
				return err
			}
			continue
		}
		b, err := os.ReadFile(f.abs)
		if err != nil {
			return err
		}
		if snapshot.HashBytes(b) != f.sum {
			return fmt.Errorf("%s: staged copy changed", f.rel)
		}
		if err := snapshot.WriteFileAtomic(abs, b, f.mode); err != nil {
			return err
		}
	}
	for _, rel := range dels {
		if err := checkParents(base, rel); err != nil {
			return err
		}
		abs := filepath.Join(base, filepath.FromSlash(rel))
		fi, err := os.Lstat(abs)
		if err == nil && (fi.Mode().IsRegular() || fi.Mode()&fs.ModeSymlink != 0) {
			err = os.Remove(abs)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
