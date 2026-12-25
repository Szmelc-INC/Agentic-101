// Package snapshot captures a harness's live config set into an immutable,
// content-addressed copy and restores it safely.
//
// Layout: <data>/snapshots/<harness>/<id>/{manifest.json,files/<rel>}. The same
// store format backs profiles (package profile). A snapshot is built in a
// ".tmp-*" dir and renamed into place, so a crash never leaves a half
// snapshot; the manifest is written last.
package snapshot

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
)

// Kinds of stored sets.
const (
	KindSnapshot = "snapshot"
	KindProfile  = "profile"
	Live         = "live" // pseudo id: the live config set
	Latest       = "latest"
	manifestName = "manifest.json"
	filesDir     = "files"
)

// Mode is a file mode that marshals as an octal string ("0644").
type Mode fs.FileMode

// MarshalJSON writes the permission bits in octal.
func (m Mode) MarshalJSON() ([]byte, error) {
	return json.Marshal(fmt.Sprintf("%04o", fs.FileMode(m).Perm()))
}

// UnmarshalJSON reads an octal string.
func (m *Mode) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil {
		return fmt.Errorf("mode %q: %w", s, err)
	}
	*m = Mode(fs.FileMode(v).Perm())
	return nil
}

// Entry is one captured file: a regular file (SHA256 of content) or a
// symlink (Link target, no content).
type Entry struct {
	Path   string `json:"path"` // slash path relative to home
	SHA256 string `json:"sha256,omitempty"`
	Size   int64  `json:"size"`
	Mode   Mode   `json:"mode"`
	Link   string `json:"link,omitempty"`
}

// Manifest describes a stored set.
type Manifest struct {
	Version int       `json:"version"`
	Kind    string    `json:"kind"`
	ID      string    `json:"id"`
	Harness string    `json:"harness"`
	Time    time.Time `json:"time"`
	Label   string    `json:"label,omitempty"`
	Source  string    `json:"source,omitempty"` // live | snapshot:<id> | profile:<name>
	Entries []Entry   `json:"entries"`
}

// Snapshot is a manifest plus where it is stored.
type Snapshot struct {
	Manifest
	Dir string `json:"dir"`
}

// Size is the total content size.
func (s Snapshot) Size() int64 {
	var n int64
	for _, e := range s.Entries {
		n += e.Size
	}
	return n
}

// FilePath is where the stored content of rel lives.
func (s Snapshot) FilePath(rel string) string {
	return filepath.Join(s.Dir, filesDir, filepath.FromSlash(rel))
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidName checks a snapshot id or profile name: [A-Za-z0-9._-], no leading
// dot or dash, no "..".
func ValidName(s string) error {
	if !nameRe.MatchString(s) || strings.Contains(s, "..") {
		return fmt.Errorf("invalid name %q (use letters, digits, '.', '_', '-')", s)
	}
	return nil
}

// Sanitize turns a free label into a name fragment.
func Sanitize(label string) string {
	var b strings.Builder
	for _, r := range label {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-.")
	for strings.Contains(s, "..") {
		s = strings.ReplaceAll(s, "..", ".")
	}
	if len(s) > 48 {
		s = strings.TrimRight(s[:48], "-.")
	}
	return s
}

// DataDir is $XDG_DATA_HOME/agentic (default ~/.local/share/agentic).
func DataDir() (string, error) {
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "agentic"), nil
	}
	home, err := harness.Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "agentic"), nil
}

// StoreDir is <data>/<kind>s/<harness> (not created).
func StoreDir(kind, h string) (string, error) {
	d, err := DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, kind+"s", h), nil
}

// MkdirPrivate creates dir (and parents) with mode 0700.
func MkdirPrivate(dir string) error { return os.MkdirAll(dir, 0o700) }

// Capture copies the live set of h into a new stored set named m.ID under
// parent. If uniq, a taken id gets "-2", "-3", ... appended; otherwise a taken
// id is an error.
func Capture(h harness.Harness, parent string, m Manifest, uniq bool) (Snapshot, error) {
	home, err := harness.Home()
	if err != nil {
		return Snapshot{}, err
	}
	files, err := h.Files(home)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read live %s config: %w", h.Name, err)
	}
	return build(parent, m, uniq, func(tmp string) ([]Entry, error) {
		var es []Entry
		for _, f := range files {
			if !h.InScope(f.Rel) {
				continue
			}
			e := Entry{Path: f.Rel, Mode: Mode(f.Mode.Perm())}
			if f.IsLink() {
				e.Link = f.Link
			} else if e.SHA256, e.Size, err = copyFile(f.Abs, filepath.Join(tmp, filesDir, filepath.FromSlash(f.Rel))); err != nil {
				return nil, err
			}
			es = append(es, e)
		}
		return es, nil
	})
}

// Copy duplicates a stored set (verifying every hash) under parent as m.ID.
func Copy(src Snapshot, parent string, m Manifest, uniq bool) (Snapshot, error) {
	return build(parent, m, uniq, func(tmp string) ([]Entry, error) {
		es := make([]Entry, 0, len(src.Entries))
		for _, e := range src.Entries {
			if e.Link == "" {
				sum, _, err := copyFile(src.FilePath(e.Path), filepath.Join(tmp, filesDir, filepath.FromSlash(e.Path)))
				if err != nil {
					return nil, err
				}
				if sum != e.SHA256 {
					return nil, fmt.Errorf("%s: stored file is corrupt (sha256 mismatch)", e.Path)
				}
			}
			es = append(es, e)
		}
		return es, nil
	})
}

func build(parent string, m Manifest, uniq bool, fill func(tmp string) ([]Entry, error)) (Snapshot, error) {
	if err := ValidName(m.ID); err != nil {
		return Snapshot{}, err
	}
	if err := MkdirPrivate(parent); err != nil {
		return Snapshot{}, err
	}
	tmp, err := os.MkdirTemp(parent, ".tmp-")
	if err != nil {
		return Snapshot{}, err
	}
	defer os.RemoveAll(tmp) // no-op after a successful rename
	if err := os.Chmod(tmp, 0o700); err != nil {
		return Snapshot{}, err
	}
	if err := MkdirPrivate(filepath.Join(tmp, filesDir)); err != nil {
		return Snapshot{}, err
	}
	es, err := fill(tmp)
	if err != nil {
		return Snapshot{}, err
	}
	sort.Slice(es, func(i, j int) bool { return es[i].Path < es[j].Path })
	m.Version, m.Entries = 1, es
	if m.Entries == nil {
		m.Entries = []Entry{}
	}
	if m.Time.IsZero() {
		m.Time = time.Now()
	}
	base := m.ID
	for n := 2; ; n++ {
		b, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return Snapshot{}, err
		}
		if err := os.WriteFile(filepath.Join(tmp, manifestName), append(b, '\n'), 0o600); err != nil {
			return Snapshot{}, err
		}
		dst := filepath.Join(parent, m.ID)
		// os.Rename never replaces an existing directory (and the kernel refuses
		// a non-empty one), so a taken id is never overwritten, even in a race.
		if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
			rerr := os.Rename(tmp, dst)
			if rerr == nil {
				return Snapshot{Manifest: m, Dir: dst}, nil
			}
			if _, err := os.Lstat(dst); err != nil {
				return Snapshot{}, rerr
			}
		} else if err != nil {
			return Snapshot{}, err
		}
		if !uniq || n > 999 {
			return Snapshot{}, fmt.Errorf("%s %q already exists", m.Kind, m.ID)
		}
		m.ID = fmt.Sprintf("%s-%d", base, n)
	}
}

// copyFile copies src to dst (0600, parents 0700) and returns sha256 + size.
func copyFile(src, dst string) (string, int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", 0, err
	}
	defer in.Close()
	if err := MkdirPrivate(filepath.Dir(dst)); err != nil {
		return "", 0, err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// HashBytes is the hex sha256 of b.
func HashBytes(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// LoadDir reads a stored set from dir. Every entry path must be a clean,
// local, unique slash path (no "..", not absolute), so stored content can
// never be read from or written to outside dir and home.
func LoadDir(dir string) (Snapshot, error) {
	mp := filepath.Join(dir, manifestName)
	b, err := os.ReadFile(mp)
	if err != nil {
		return Snapshot{}, err
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return Snapshot{}, fmt.Errorf("%s: %w", mp, err)
	}
	seen := map[string]bool{}
	for _, e := range m.Entries {
		if e.Path == "" || path.Clean(e.Path) != e.Path || !filepath.IsLocal(filepath.FromSlash(e.Path)) || seen[e.Path] {
			return Snapshot{}, fmt.Errorf("%s: invalid entry path %q", mp, e.Path)
		}
		seen[e.Path] = true
	}
	return Snapshot{Manifest: m, Dir: dir}, nil
}

// ListDir lists stored sets under parent, newest first (ignores .tmp-* and
// dirs without a readable manifest).
func ListDir(parent string) ([]Snapshot, error) {
	des, err := os.ReadDir(parent)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Snapshot
	for _, d := range des {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		s, err := LoadDir(filepath.Join(parent, d.Name()))
		if err != nil {
			continue
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Time.Equal(out[j].Time) {
			return out[i].Time.After(out[j].Time)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// NewID is YYYYMMDD-HHMMSS[-label].
func NewID(t time.Time, label string) string {
	id := t.Format("20060102-150405")
	if l := Sanitize(label); l != "" {
		id += "-" + l
	}
	return id
}

// Create snapshots the live config set of h.
func Create(h harness.Harness, label string) (Snapshot, error) {
	dir, err := StoreDir(KindSnapshot, h.Name)
	if err != nil {
		return Snapshot{}, err
	}
	now := time.Now()
	return Capture(h, dir, Manifest{Kind: KindSnapshot, ID: NewID(now, label), Harness: h.Name, Time: now,
		Label: Sanitize(label), Source: Live}, true)
}

// List lists snapshots of h, newest first.
func List(h harness.Harness) ([]Snapshot, error) {
	dir, err := StoreDir(KindSnapshot, h.Name)
	if err != nil {
		return nil, err
	}
	return ListDir(dir)
}

// Load reads snapshot id of h ("latest" = newest).
func Load(h harness.Harness, id string) (Snapshot, error) {
	if id == Latest {
		ss, err := List(h)
		if err != nil {
			return Snapshot{}, err
		}
		if len(ss) == 0 {
			return Snapshot{}, fmt.Errorf("no %s snapshots yet (agentic snapshot create %s)", h.Name, h.Name)
		}
		return ss[0], nil
	}
	if err := ValidName(id); err != nil {
		return Snapshot{}, err
	}
	dir, err := StoreDir(KindSnapshot, h.Name)
	if err != nil {
		return Snapshot{}, err
	}
	s, err := LoadDir(filepath.Join(dir, id))
	if os.IsNotExist(err) {
		return Snapshot{}, fmt.Errorf("no %s snapshot %q (agentic snapshot list %s)", h.Name, id, h.Name)
	}
	return s, err
}

// Prune deletes all but the newest keep snapshots of h (keep >= 1) and
// returns the removed ids.
func Prune(h harness.Harness, keep int) ([]string, error) {
	if keep < 1 {
		return nil, fmt.Errorf("keep must be >= 1 (the newest snapshot is your undo point)")
	}
	ss, err := List(h)
	if err != nil {
		return nil, err
	}
	var gone []string
	for i := keep; i < len(ss); i++ {
		if err := os.RemoveAll(ss[i].Dir); err != nil {
			return gone, err
		}
		gone = append(gone, ss[i].ID)
	}
	return gone, nil
}
