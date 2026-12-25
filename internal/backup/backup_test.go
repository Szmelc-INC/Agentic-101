package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
	"github.com/Szmelc-INC/Agentic-101/internal/snapshot"
)

const secret = "SECRET-TOKEN-do-not-archive"

type testEnv struct {
	home, data, root string
}

// setup isolates HOME/XDG dirs and builds a small claude-code config, a
// project with a .sessions/ board and some agentic data.
func setup(t *testing.T) testEnv {
	t.Helper()
	tmp := t.TempDir()
	e := testEnv{home: filepath.Join(tmp, "home"), data: filepath.Join(tmp, "data"), root: filepath.Join(tmp, "proj dir")}
	t.Setenv("HOME", e.home)
	t.Setenv("XDG_DATA_HOME", e.data)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "config"))
	t.Setenv(EnvPassphrase, "")
	t.Setenv(EnvRecipient, "")
	t.Setenv(EnvIdentity, "")
	w := func(p, s string, mode fs.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), mode); err != nil {
			t.Fatal(err)
		}
	}
	c := filepath.Join(e.home, ".claude")
	w(filepath.Join(c, "settings.json"), `{"model":"opus"}`, 0o600)
	w(filepath.Join(c, "CLAUDE.md"), "# rules\n", 0o644)
	w(filepath.Join(c, "rules", "a.md"), "rule a\n", 0o644)
	w(filepath.Join(c, "rules", ".env"), secret, 0o600)
	w(filepath.Join(c, ".credentials.json"), secret, 0o600)
	w(filepath.Join(c, "projects", "x.jsonl"), "volatile", 0o644)
	if err := os.Symlink("a.md", filepath.Join(c, "rules", "link.md")); err != nil {
		t.Fatal(err)
	}
	w(filepath.Join(e.root, ".sessions", "GOALS.md"), "# goals\n", 0o644)
	w(filepath.Join(e.root, ".sessions", "20261225-1558-x", "TASKS.md"), "| id | task | status |\n", 0o644)
	w(filepath.Join(e.root, ".sessions", "20261225-1558-x", "logs", "main.md"), "15:58 start\n", 0o644)
	w(filepath.Join(e.root, ".sessions", "20261225-1558-x", "api.key"), secret, 0o600)
	w(filepath.Join(e.data, "agentic", "ledger.json"), "{}\n", 0o600)
	w(filepath.Join(e.data, "agentic", "profiles", "claude-code", "work", "manifest.json"), "{}\n", 0o600)
	return e
}

func scopes(t *testing.T, specs ...string) []Scope {
	t.Helper()
	s, err := ParseScopes(specs)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (e testEnv) all(t *testing.T) []Scope {
	return scopes(t, "harness:claude-code", "sessions:"+e.root, "data")
}

func archiveNames(t *testing.T, ent Entry) []string {
	t.Helper()
	dir, _ := Dir()
	p, err := archivePath(dir, ent)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	if _, err := readArchive(p, ent, func(_ Manifest, _ int, _ string, h *tar.Header, _ io.Reader) error {
		names = append(names, h.Name)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return names
}

// sameFile asserts dst is a byte-for-byte (or same-link) copy of src.
func sameFile(t *testing.T, src, dst string) {
	t.Helper()
	si, err := os.Lstat(src)
	if err != nil {
		t.Fatal(err)
	}
	di, err := os.Lstat(dst)
	if err != nil {
		t.Fatalf("missing %s: %v", dst, err)
	}
	if si.Mode()&fs.ModeSymlink != 0 {
		a, _ := os.Readlink(src)
		b, err := os.Readlink(dst)
		if err != nil || a != b {
			t.Fatalf("%s: link %q, want %q (%v)", dst, b, a, err)
		}
		return
	}
	a, _ := os.ReadFile(src)
	b, _ := os.ReadFile(dst)
	if !bytes.Equal(a, b) || si.Mode().Perm() != di.Mode().Perm() {
		t.Fatalf("%s differs from %s (%o vs %o)", dst, src, di.Mode().Perm(), si.Mode().Perm())
	}
}

func TestRunListVerifyRestoreTo(t *testing.T) {
	e := setup(t)
	ent, err := Run(e.all(t), RunOptions{Label: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(ent.ID, "-first") || ent.File != ent.ID+".tar.gz" || ent.Files != 9 || ent.Size == 0 {
		t.Fatalf("entry: %+v", ent)
	}
	if fi, err := os.Stat(ent.Path); err != nil || fi.Size() != ent.Size {
		t.Fatalf("archive: %v", err)
	}
	es, err := List()
	if err != nil || len(es) != 1 || es[0].SHA256 != ent.SHA256 || len(es[0].Scopes) != 3 {
		t.Fatalf("list: %+v %v", es, err)
	}
	v, err := Verify(ent.ID, VerifyOptions{})
	if err != nil || !v.OK || !v.TarChecked || v.Files != 9 {
		t.Fatalf("verify: %+v %v", v, err)
	}

	// Secrets and volatile dirs are never archived.
	raw, _ := os.ReadFile(ent.Path)
	gz, _ := gzip.NewReader(bytes.NewReader(raw))
	plain, _ := io.ReadAll(gz)
	if bytes.Contains(plain, []byte(secret)) {
		t.Fatal("secret content found in the archive")
	}
	for _, n := range archiveNames(t, ent) {
		if strings.Contains(n, "credentials") || strings.HasSuffix(n, ".env") || strings.HasSuffix(n, ".key") ||
			strings.Contains(n, "/projects/") || strings.HasPrefix(n, "data/backups") {
			t.Fatalf("excluded path archived: %s", n)
		}
	}

	out := filepath.Join(t.TempDir(), "out")
	r, err := Restore(ent.ID, RestoreOptions{To: out})
	if err != nil {
		t.Fatal(err)
	}
	if r.PreBackup != "" || r.Changes() != 9 {
		t.Fatalf("restore --to: %+v", r)
	}
	for _, rel := range []string{".claude/settings.json", ".claude/CLAUDE.md", ".claude/rules/a.md", ".claude/rules/link.md"} {
		sameFile(t, filepath.Join(e.home, rel), filepath.Join(out, "harness", "claude-code", rel))
	}
	for _, rel := range []string{"GOALS.md", "20261225-1558-x/TASKS.md", "20261225-1558-x/logs/main.md"} {
		sameFile(t, filepath.Join(e.root, ".sessions", rel), filepath.Join(out, "sessions", rel))
	}
	sameFile(t, filepath.Join(e.data, "agentic", "ledger.json"), filepath.Join(out, "data", "ledger.json"))
	if _, err := os.Lstat(filepath.Join(out, "data", "backups")); err == nil {
		t.Fatal("backups dir restored into data")
	}

	// Scope filter, latest, unknown scope, unique ids.
	r, err = Restore(Latest, RestoreOptions{To: filepath.Join(t.TempDir(), "o2"), Scopes: []string{"sessions"}, DryRun: true})
	if err != nil || len(r.Parts) != 1 || r.Parts[0].Scope != "sessions:"+e.root {
		t.Fatalf("filter: %+v %v", r, err)
	}
	if _, err := Restore(ent.ID, RestoreOptions{To: out, Scopes: []string{"harness:nope"}}); err == nil {
		t.Fatal("unknown scope filter accepted")
	}
	fixed := func() time.Time { return ent.Time }
	e2, err := Run(scopes(t, "data"), RunOptions{Label: "first", Now: fixed})
	if err != nil || e2.ID != ent.ID+"-2" {
		t.Fatalf("unique id: %+v %v", e2, err)
	}
}

func TestDefaultScopes(t *testing.T) {
	e := setup(t)
	if got := DefaultScopes(e.root); len(got) != 2 || got[0] != "harness:claude-code" || got[1] != "sessions:"+e.root {
		t.Fatalf("with .sessions: %v", got)
	}
	if got := DefaultScopes(e.home); len(got) != 1 {
		t.Fatalf("without .sessions: %v", got)
	}
}

func TestRestoreInPlaceHarness(t *testing.T) {
	e := setup(t)
	h, _ := harness.Get("claude-code")
	ent, err := Run(scopes(t, "harness"), RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c := filepath.Join(e.home, ".claude")
	os.WriteFile(filepath.Join(c, "settings.json"), []byte(`{"model":"haiku"}`), 0o600)
	os.Remove(filepath.Join(c, "CLAUDE.md"))
	os.WriteFile(filepath.Join(c, "rules", "new.md"), []byte("new\n"), 0o644)

	dry, err := Restore(ent.ID, RestoreOptions{Exact: true, DryRun: true})
	if err != nil || dry.Changes() != 3 {
		t.Fatalf("dry run: %+v %v", dry, err)
	}
	if ss, _ := snapshot.List(h); len(ss) != 0 {
		t.Fatal("dry run took a snapshot")
	}
	if b, _ := os.ReadFile(filepath.Join(c, "settings.json")); !strings.Contains(string(b), "haiku") {
		t.Fatal("dry run wrote")
	}

	r, err := Restore(ent.ID, RestoreOptions{Exact: true})
	if err != nil {
		t.Fatal(err)
	}
	p := r.Parts[0]
	if p.PreSnapshot == "" || !strings.Contains(p.Undo, "snapshot restore claude-code "+p.PreSnapshot) || r.PreBackup != "" {
		t.Fatalf("no pre-restore snapshot: %+v", r)
	}
	ss, _ := snapshot.List(h)
	if len(ss) != 1 || ss[0].ID != p.PreSnapshot {
		t.Fatalf("snapshots: %+v", ss)
	}
	// The pre-restore snapshot holds the modified state (undoable).
	pre, _ := os.ReadFile(ss[0].FilePath(".claude/settings.json"))
	if !strings.Contains(string(pre), "haiku") {
		t.Fatalf("pre-restore snapshot content: %s", pre)
	}
	if b, _ := os.ReadFile(filepath.Join(c, "settings.json")); string(b) != `{"model":"opus"}` {
		t.Fatalf("settings not restored: %s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(c, "CLAUDE.md")); string(b) != "# rules\n" {
		t.Fatal("CLAUDE.md not restored")
	}
	if _, err := os.Lstat(filepath.Join(c, "rules", "new.md")); err == nil {
		t.Fatal("--exact kept a file the backup lacks")
	}
	if b, _ := os.ReadFile(filepath.Join(c, ".credentials.json")); string(b) != secret {
		t.Fatal("secret touched by --exact")
	}
	if b, _ := os.ReadFile(filepath.Join(c, "rules", ".env")); string(b) != secret {
		t.Fatal("secret in rules/ touched by --exact")
	}
	again, err := Restore(ent.ID, RestoreOptions{Exact: true})
	if err != nil || again.Changes() != 0 {
		t.Fatalf("second restore not a no-op: %+v %v", again, err)
	}
}

func TestRestoreInPlaceSessions(t *testing.T) {
	e := setup(t)
	ent, err := Run(scopes(t, "sessions:"+e.root), RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tasks := filepath.Join(e.root, ".sessions", "20261225-1558-x", "TASKS.md")
	os.WriteFile(tasks, []byte("broken\n"), 0o644)
	extra := filepath.Join(e.root, ".sessions", "extra.md")
	os.WriteFile(extra, []byte("x"), 0o644)
	r, err := Restore(ent.ID, RestoreOptions{Exact: true})
	if err != nil {
		t.Fatal(err)
	}
	if r.PreBackup == "" || r.Changes() != 2 || !strings.Contains(r.Parts[0].Undo, r.PreBackup) {
		t.Fatalf("result: %+v", r)
	}
	if b, _ := os.ReadFile(tasks); string(b) != "| id | task | status |\n" {
		t.Fatalf("TASKS.md: %s", b)
	}
	if _, err := os.Lstat(extra); err == nil {
		t.Fatal("extra file kept with --exact")
	}
	if b, _ := os.ReadFile(filepath.Join(e.root, ".sessions", "20261225-1558-x", "api.key")); string(b) != secret {
		t.Fatal("secret deleted by --exact")
	}
	// The pre-restore backup holds the broken state.
	out := t.TempDir()
	if _, err := Restore(r.PreBackup, RestoreOptions{To: out}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "sessions", "20261225-1558-x", "TASKS.md")); string(b) != "broken\n" {
		t.Fatalf("pre-restore backup: %s", b)
	}
}

func TestRestoreDeletedSessions(t *testing.T) {
	e := setup(t)
	ent, err := Run(scopes(t, "sessions:"+e.root), RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(e.root, ".sessions")); err != nil {
		t.Fatal(err)
	}
	r, err := Restore(ent.ID, RestoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if r.PreBackup != "" || r.Changes() != 3 {
		t.Fatalf("result: %+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(e.root, ".sessions", "20261225-1558-x", "TASKS.md")); string(b) != "| id | task | status |\n" {
		t.Fatalf("TASKS.md not restored: %q", b)
	}
}

type item struct {
	h    tar.Header
	body string
}

// craft writes a hand-made archive and indexes it (zip-slip tests).
func craft(t *testing.T, id string, m Manifest, items []item) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	mb, _ := json.Marshal(m)
	tw.WriteHeader(&tar.Header{Name: manifestName, Mode: 0o600, Size: int64(len(mb)), Typeflag: tar.TypeReg})
	tw.Write(mb)
	for _, it := range items {
		h := it.h
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(it.body))
		}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(it.body))
	}
	tw.Close()
	gz.Close()
	dir, _ := Dir()
	snapshot.MkdirPrivate(dir)
	name := id + ".tar.gz"
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	ix, _ := loadIndex(dir)
	ix.Backups = append(ix.Backups, Entry{ID: id, Time: time.Now(), File: name, Size: int64(buf.Len()),
		SHA256: hex.EncodeToString(sum[:]), Files: len(items)})
	if err := saveIndex(dir, ix); err != nil {
		t.Fatal(err)
	}
}

func TestZipSlipRejected(t *testing.T) {
	e := setup(t)
	m := Manifest{Version: 1, ID: "x", Time: time.Now(), Parts: []Part{
		{Scope: "harness:claude-code", Prefix: "harness/claude-code"}, {Scope: "data", Prefix: "data"}}}
	reg := func(name string) item { return item{h: tar.Header{Name: name, Typeflag: tar.TypeReg}, body: "pwned"} }
	cases := map[string][]item{
		"dotdot":       {reg("../../evil")},
		"absolute":     {reg("/tmp/evil")},
		"inner-dotdot": {reg("harness/claude-code/../../../evil")},
		"no-scope":     {reg("elsewhere/evil")},
		"out-of-scope": {reg("harness/claude-code/.bashrc")},
		"secret":       {reg("harness/claude-code/.claude/.credentials.json")},
		"data-backups": {reg("data/backups/index.json")},
		"hardlink":     {{h: tar.Header{Name: "data/hl", Typeflag: tar.TypeLink, Linkname: "/etc/passwd"}}},
		"device":       {{h: tar.Header{Name: "data/dev", Typeflag: tar.TypeChar}}},
		"symlink-parent": {
			{h: tar.Header{Name: "data/x", Typeflag: tar.TypeSymlink, Linkname: e.home}},
			reg("data/x/pwned"),
		},
		"symlink-after-dir": {reg("data/y/f"), {h: tar.Header{Name: "data/y", Typeflag: tar.TypeSymlink, Linkname: "/"}}},
		"duplicate":         {reg("data/dup"), reg("data/dup")},
	}
	for name, items := range cases {
		t.Run(name, func(t *testing.T) {
			id := "20261225-000000-" + name
			craft(t, id, m, items)
			out := filepath.Join(t.TempDir(), "out")
			if _, err := Restore(id, RestoreOptions{To: out}); err == nil {
				t.Fatal("malicious archive accepted")
			}
			if _, err := Restore(id, RestoreOptions{}); err == nil {
				t.Fatal("malicious archive accepted in place")
			}
			if _, err := os.Lstat(out); err == nil {
				t.Fatal("something was written to --to")
			}
			if v, _ := Verify(id, VerifyOptions{}); v.OK {
				t.Fatal("verify passed a malicious archive")
			}
			for _, p := range []string{filepath.Join(e.home, "pwned"), filepath.Join(e.home, ".bashrc"), "/tmp/evil"} {
				if b, err := os.ReadFile(p); err == nil && string(b) == "pwned" {
					t.Fatalf("wrote %s", p)
				}
			}
		})
	}
	// A symlinked parent in the live target is refused too.
	craft(t, "20261225-000001-ok", Manifest{Version: 1, Parts: []Part{{Scope: "data", Prefix: "data"}}},
		[]item{reg("data/sub/f")})
	out := t.TempDir()
	os.MkdirAll(filepath.Join(out, "data"), 0o755)
	os.Symlink(e.home, filepath.Join(out, "data", "sub"))
	if _, err := Restore("20261225-000001-ok", RestoreOptions{To: out}); err == nil {
		t.Fatal("wrote through a symlinked target parent")
	}
	if _, err := os.Lstat(filepath.Join(e.home, "f")); err == nil {
		t.Fatal("file landed outside the target")
	}
}

func TestChecksumMismatch(t *testing.T) {
	setup(t)
	ent, err := Run(scopes(t, "harness"), RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(ent.Path, os.O_WRONLY|os.O_APPEND, 0)
	f.Write([]byte("x"))
	f.Close()
	v, err := Verify(ent.ID, VerifyOptions{})
	if err != nil || v.OK || !strings.Contains(v.Error, "checksum") {
		t.Fatalf("verify: %+v %v", v, err)
	}
	if _, err := Restore(ent.ID, RestoreOptions{To: t.TempDir()}); err == nil {
		t.Fatal("restored a corrupt archive")
	}
}

func TestPrune(t *testing.T) {
	setup(t)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	var ids []string
	for _, age := range []time.Duration{0, 24 * time.Hour, 3 * 24 * time.Hour, 10 * 24 * time.Hour} {
		at := now.Add(-age)
		ent, err := Run(scopes(t, "data"), RunOptions{Now: func() time.Time { return at }})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, ent.ID)
	}
	clock := func() time.Time { return now }
	if _, err := Prune(PruneOptions{}); err == nil {
		t.Fatal("prune without criteria accepted")
	}
	gone, err := Prune(PruneOptions{Keep: 1, DryRun: true, Now: clock})
	if err != nil || len(gone) != 3 {
		t.Fatalf("dry run: %v %v", gone, err)
	}
	if es, _ := List(); len(es) != 4 {
		t.Fatal("dry run removed entries")
	}
	gone, err = Prune(PruneOptions{Keep: 1, OlderThan: 2 * 24 * time.Hour, Now: clock})
	if err != nil || len(gone) != 2 || gone[0].ID != ids[2] || gone[1].ID != ids[3] {
		t.Fatalf("prune: %+v %v", gone, err)
	}
	for _, g := range gone {
		if _, err := os.Stat(g.Path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("archive %s kept", g.Path)
		}
	}
	// The newest backup survives even when everything is "old".
	gone, err = Prune(PruneOptions{OlderThan: time.Nanosecond, Now: func() time.Time { return now.Add(time.Hour) }})
	if err != nil || len(gone) != 1 || gone[0].ID != ids[1] {
		t.Fatalf("prune all-old: %+v %v", gone, err)
	}
	if es, _ := List(); len(es) != 1 || es[0].ID != ids[0] {
		t.Fatalf("left: %+v", es)
	}
}

func TestParseAge(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"": 0, "30d": 30 * 24 * time.Hour, "2w": 14 * 24 * time.Hour, "36h": 36 * time.Hour,
		"1w3d": 10 * 24 * time.Hour, "1d12h": 36 * time.Hour, "90m": 90 * time.Minute,
	} {
		got, err := ParseAge(in)
		if err != nil || got != want {
			t.Errorf("ParseAge(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"x", "3y", "d", "-5h", "5d-"} {
		if _, err := ParseAge(bad); err == nil {
			t.Errorf("ParseAge(%q) accepted", bad)
		}
	}
}

func TestParseScope(t *testing.T) {
	ok := map[string]string{"harness": "harness:claude-code", "harness:claude-code": "harness:claude-code",
		"data": "data", "sessions:/a/b/../c": "sessions:/a/c"}
	for in, want := range ok {
		s, err := ParseScope(in)
		if err != nil || s.String() != want {
			t.Errorf("ParseScope(%q) = %v, %v; want %s", in, s, err, want)
		}
	}
	for _, bad := range []string{"", "harness:nope", "sessions", "sessions:rel/path", "data:x", "home", "data\n"} {
		if _, err := ParseScope(bad); err == nil {
			t.Errorf("ParseScope(%q) accepted", bad)
		}
	}
}
