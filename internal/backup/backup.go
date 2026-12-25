// Package backup archives harness config sets, project session boards and
// the agentic data dir into tar.gz files under <data>/backups/, with an
// index, optional encryption (gpg or age), verification, retention and a safe
// restore.
//
// Layout: <data>/backups/<id>.tar.gz[.gpg|.age] plus <data>/backups/index.json.
// Inside an archive the first entry is MANIFEST.json (id, time, parts); every
// other entry is <part prefix>/<rel>, e.g. harness/claude-code/.claude/settings.json,
// sessions/20261225-1558-x/TASKS.md, data/profiles/....
//
// Safety rules:
//   - secrets (harness.HardExclusions without a trailing "/") are never
//     archived, for any scope; harness scopes use exactly the snapshot file set;
//   - symlinks are stored as links and never followed;
//   - archives and the index are written to a temp file and renamed;
//   - restore validates every entry (no absolute paths, no "..", only inside
//     its scope, no hardlinks/devices, no writes through symlinked parents)
//     before anything outside a private staging dir is touched;
//   - restoring in place first takes an undo point: a pre-restore snapshot
//     (harness scopes, via snapshot.Apply) or a pre-restore backup
//     (sessions/data scopes).
package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
	"github.com/Szmelc-INC/Agentic-101/internal/session"
	"github.com/Szmelc-INC/Agentic-101/internal/snapshot"
)

// Scope kinds.
const (
	KindHarness  = "harness"
	KindSessions = "sessions"
	KindData     = "data"

	manifestName = "MANIFEST.json"
	indexName    = "index.json"
	dirName      = "backups"
	extTarGz     = ".tar.gz"
)

// Scope is one thing a backup covers.
type Scope struct {
	Kind string `json:"kind"`
	Arg  string `json:"arg,omitempty"` // harness name | absolute project root | ""
}

// String is the scope spec: harness:<name>, sessions:<root>, data.
func (s Scope) String() string {
	if s.Arg == "" {
		return s.Kind
	}
	return s.Kind + ":" + s.Arg
}

// ParseScope parses a scope spec. "harness" alone means the default
// harness; a sessions root must be absolute (callers resolve it first).
func ParseScope(spec string) (Scope, error) {
	if spec == "" || strings.ContainsFunc(spec, unicode.IsControl) {
		return Scope{}, fmt.Errorf("invalid scope %q", spec)
	}
	kind, arg, _ := strings.Cut(spec, ":")
	switch kind {
	case KindHarness:
		if arg == "" {
			arg = harness.Default
		}
		if _, err := harness.Get(arg); err != nil {
			return Scope{}, err
		}
	case KindSessions:
		if arg == "" || !filepath.IsAbs(arg) {
			return Scope{}, fmt.Errorf("scope %q: sessions needs an absolute project root (sessions:/path/to/project)", spec)
		}
		arg = filepath.Clean(arg)
	case KindData:
		if arg != "" {
			return Scope{}, fmt.Errorf("scope %q: data takes no argument", spec)
		}
	default:
		return Scope{}, fmt.Errorf("unknown scope %q (want harness:<name>, sessions:<root> or data)", spec)
	}
	return Scope{Kind: kind, Arg: arg}, nil
}

// ParseScopes parses and de-duplicates specs (order kept).
func ParseScopes(specs []string) ([]Scope, error) {
	var out []Scope
	seen := map[string]bool{}
	for _, sp := range specs {
		s, err := ParseScope(sp)
		if err != nil {
			return nil, err
		}
		if !seen[s.String()] {
			seen[s.String()] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no scope given")
	}
	return out, nil
}

// DefaultScopes is what `backup run` covers without --scope: the default
// harness plus the session boards of root (when root has a .sessions/ dir).
func DefaultScopes(root string) []string {
	out := []string{KindHarness + ":" + harness.Default}
	if root != "" && filepath.IsAbs(root) {
		if fi, err := os.Stat(filepath.Join(root, session.Dir)); err == nil && fi.IsDir() {
			out = append(out, KindSessions+":"+filepath.Clean(root))
		}
	}
	return out
}

// Part is one scope inside an archive.
type Part struct {
	Scope  string `json:"scope"`
	Prefix string `json:"prefix"` // archive dir of this part
	Source string `json:"source"` // dir the paths were relative to at backup time
	Files  int    `json:"files"`
}

// Manifest is the first entry of every archive.
type Manifest struct {
	Version int       `json:"version"`
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Parts   []Part    `json:"parts"`
}

// Entry is one backup in the index.
type Entry struct {
	ID        string    `json:"id"`
	Time      time.Time `json:"time"`
	Label     string    `json:"label,omitempty"`
	Scopes    []string  `json:"scopes"`
	File      string    `json:"file"` // base name inside the backups dir
	Path      string    `json:"path"` // absolute path (informational; File is authoritative)
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	Files     int       `json:"files"`
	Encrypted string    `json:"encrypted,omitempty"` // "", gpg, age
}

type index struct {
	Version int     `json:"version"`
	Backups []Entry `json:"backups"`
}

// Dir is <data>/backups (not created).
func Dir() (string, error) {
	d, err := snapshot.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, dirName), nil
}

func loadIndex(dir string) (index, error) {
	b, err := os.ReadFile(filepath.Join(dir, indexName))
	if errors.Is(err, fs.ErrNotExist) {
		return index{Version: 1}, nil
	}
	if err != nil {
		return index{}, err
	}
	var ix index
	if err := json.Unmarshal(b, &ix); err != nil {
		return index{}, fmt.Errorf("%s: %w", filepath.Join(dir, indexName), err)
	}
	return ix, nil
}

func saveIndex(dir string, ix index) error {
	ix.Version = 1
	if ix.Backups == nil {
		ix.Backups = []Entry{}
	}
	sortEntries(ix.Backups)
	b, err := json.MarshalIndent(ix, "", "  ")
	if err != nil {
		return err
	}
	if err := snapshot.MkdirPrivate(dir); err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(filepath.Join(dir, indexName), append(b, '\n'), 0o600)
}

func sortEntries(es []Entry) {
	sort.SliceStable(es, func(i, j int) bool {
		if !es[i].Time.Equal(es[j].Time) {
			return es[i].Time.After(es[j].Time)
		}
		return es[i].ID > es[j].ID
	})
}

// List returns the indexed backups, newest first.
func List() ([]Entry, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	ix, err := loadIndex(dir)
	if err != nil {
		return nil, err
	}
	sortEntries(ix.Backups)
	if ix.Backups == nil {
		return []Entry{}, nil
	}
	return ix.Backups, nil
}

// Latest is the pseudo id of the newest backup.
const Latest = "latest"

var fileRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}\.tar\.gz(\.gpg|\.age)?$`)

// Get returns the index entry for id ("latest" = newest).
func Get(id string) (Entry, error) {
	es, err := List()
	if err != nil {
		return Entry{}, err
	}
	if id == Latest {
		if len(es) == 0 {
			return Entry{}, errors.New("no backups yet (agentic backup run)")
		}
		return es[0], nil
	}
	if err := snapshot.ValidName(id); err != nil {
		return Entry{}, err
	}
	for _, e := range es {
		if e.ID == id {
			return e, nil
		}
	}
	return Entry{}, fmt.Errorf("no backup %q (agentic backup list)", id)
}

// archivePath is where e's archive lives; it never leaves the backups dir.
func archivePath(dir string, e Entry) (string, error) {
	if !fileRe.MatchString(e.File) || strings.Contains(e.File, "..") || !strings.HasPrefix(e.File, e.ID+extTarGz) {
		return "", fmt.Errorf("backup %q: invalid archive name %q in index", e.ID, e.File)
	}
	return filepath.Join(dir, e.File), nil
}

// secretGlobs are the per-segment secret patterns of the harness package.
func secretGlobs() []string {
	var out []string
	for _, g := range harness.HardExclusions() {
		if !strings.HasSuffix(g, "/") {
			out = append(out, g)
		}
	}
	return out
}

// isSecret reports whether any segment of rel matches a secret glob.
func isSecret(rel string) bool {
	globs := secretGlobs()
	for _, s := range strings.Split(rel, "/") {
		ls := strings.ToLower(s)
		for _, g := range globs {
			if ok, _ := path.Match(g, ls); ok {
				return true
			}
		}
	}
	return false
}

func cleanRel(rel string) bool {
	return rel != "" && path.Clean(rel) == rel && filepath.IsLocal(filepath.FromSlash(rel))
}

// inScope reports whether rel (relative to the part source) may be archived
// or restored for a scope.
func inScope(s Scope, rel string) bool {
	if !cleanRel(rel) || isSecret(rel) {
		return false
	}
	switch s.Kind {
	case KindHarness:
		h, err := harness.Get(s.Arg)
		return err == nil && h.InScope(rel)
	case KindData:
		first, _, _ := strings.Cut(rel, "/")
		return first != dirName && !strings.HasPrefix(first, ".tmp-")
	case KindSessions:
		return true
	}
	return false
}

// source is the live dir a scope's paths are relative to.
func source(s Scope) (string, error) {
	switch s.Kind {
	case KindHarness:
		return harness.Home()
	case KindSessions:
		return filepath.Join(s.Arg, session.Dir), nil
	case KindData:
		return snapshot.DataDir()
	}
	return "", fmt.Errorf("unknown scope kind %q", s.Kind)
}

func basePrefix(s Scope) string {
	switch s.Kind {
	case KindHarness:
		return KindHarness + "/" + s.Arg
	case KindSessions:
		return KindSessions
	}
	return KindData
}

// liveFile is one file to archive.
type liveFile struct {
	rel  string
	abs  string
	mode fs.FileMode
	link string
}

// collect lists the live files of a scope (sorted, symlinks not followed).
func collect(s Scope, src string) ([]liveFile, error) {
	var out []liveFile
	switch s.Kind {
	case KindHarness:
		h, err := harness.Get(s.Arg)
		if err != nil {
			return nil, err
		}
		fs, err := h.Files(src)
		if err != nil {
			return nil, fmt.Errorf("read live %s config: %w", h.Name, err)
		}
		for _, f := range fs {
			if inScope(s, f.Rel) {
				out = append(out, liveFile{rel: f.Rel, abs: f.Abs, mode: f.Mode, link: f.Link})
			}
		}
		return out, nil
	case KindSessions:
		fi, err := os.Lstat(src)
		if err != nil || !fi.IsDir() {
			return nil, fmt.Errorf("scope %s: no %s/ directory under %s", s, session.Dir, s.Arg)
		}
	case KindData:
		if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
	}
	err := filepath.WalkDir(src, func(ap string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ap == src {
			return nil
		}
		rel, err := filepath.Rel(src, ap)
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
		if d.IsDir() {
			return nil
		}
		if d.Type()&fs.ModeSymlink == 0 && !d.Type().IsRegular() {
			return nil
		}
		info, err := os.Lstat(ap)
		if err != nil {
			return err
		}
		f := liveFile{rel: rel, abs: ap, mode: info.Mode()}
		if f.mode&fs.ModeSymlink != 0 {
			if f.link, err = os.Readlink(ap); err != nil {
				return err
			}
		}
		out = append(out, f)
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return out, err
}
