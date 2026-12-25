package snapshot

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
)

// TestMain points HOME and XDG_DATA_HOME at temp dirs so no test can ever
// touch the real ~/.claude, even one that forgets t.Setenv.
func TestMain(m *testing.M) {
	d, err := os.MkdirTemp("", "snapshot-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", filepath.Join(d, "home"))
	os.Setenv("XDG_DATA_HOME", filepath.Join(d, "data"))
	code := m.Run()
	os.RemoveAll(d)
	os.Exit(code)
}

// env gives each test a fresh HOME with a small ~/.claude and a fresh data dir.
func env(t *testing.T) (harness.Harness, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	put(t, home, ".claude/settings.json", `{"env":{"ANTHROPIC_API_KEY":"sk-ant-aaaaaaaaaaaaaaaa"}}`, 0o600)
	put(t, home, ".claude/CLAUDE.md", "line1\nline2\nline3\n", 0o644)
	put(t, home, ".claude/rules/a.md", "rule a\n", 0o644)
	put(t, home, ".claude/rules/x/b.md", "rule b\n", 0o644)
	put(t, home, ".claude/commands/run.sh", "#!/bin/sh\necho hi\n", 0o755)
	put(t, home, ".claude/.credentials.json", "SECRET-TOP", 0o600)
	put(t, home, ".claude/rules/x/.credentials.json", "SECRET-NESTED", 0o600)
	put(t, home, ".claude/projects/p/s.jsonl", "volatile", 0o644)
	h, err := harness.Get("claude-code")
	if err != nil {
		t.Fatal(err)
	}
	return h, home
}

func put(t *testing.T, home, rel, s string, mode fs.FileMode) {
	t.Helper()
	p := filepath.Join(home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, home, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// tree maps every path under root to mode + content (or link target).
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			l, _ := os.Readlink(p)
			out[rel] = "link:" + l
		case fi.IsDir():
			out[rel] = "dir"
		default:
			b, _ := os.ReadFile(p)
			out[rel] = fi.Mode().Perm().String() + ":" + string(b)
		}
		return nil
	})
	if os.IsNotExist(err) {
		return out
	}
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameTree(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %s = %q, want %q", what, k, got[k], v)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s: unexpected %s", what, k)
		}
	}
}

func TestCreateManifest(t *testing.T) {
	h, _ := env(t)
	s, err := Create(h, "first try!")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^\d{8}-\d{6}-first-try$`).MatchString(s.ID) {
		t.Fatalf("id %q", s.ID)
	}
	want := map[string]fs.FileMode{".claude/CLAUDE.md": 0o644, ".claude/commands/run.sh": 0o755,
		".claude/rules/a.md": 0o644, ".claude/rules/x/b.md": 0o644, ".claude/settings.json": 0o600}
	if len(s.Entries) != len(want) {
		t.Fatalf("entries %+v", s.Entries)
	}
	for _, e := range s.Entries {
		m, ok := want[e.Path]
		if !ok || fs.FileMode(e.Mode) != m {
			t.Errorf("entry %+v (want mode %o)", e, m)
		}
		b, err := os.ReadFile(s.FilePath(e.Path))
		if err != nil || HashBytes(b) != e.SHA256 || int64(len(b)) != e.Size {
			t.Errorf("%s: stored copy does not match manifest (%v)", e.Path, err)
		}
		if fi, _ := os.Stat(s.FilePath(e.Path)); fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: stored with %v, want private 0600", e.Path, fi.Mode().Perm())
		}
	}
	for _, d := range []string{filepath.Dir(s.Dir), s.Dir, filepath.Join(s.Dir, "files")} {
		if fi, _ := os.Stat(d); fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v, want 0700", d, fi.Mode().Perm())
		}
	}
	b, _ := os.ReadFile(filepath.Join(s.Dir, "manifest.json"))
	if !strings.Contains(string(b), `"mode": "0755"`) || strings.Contains(string(b), "SECRET") {
		t.Fatalf("manifest: %s", b)
	}
	l, err := Load(h, s.ID)
	if err != nil || l.ID != s.ID || len(l.Entries) != 5 || !l.Time.Equal(s.Time) {
		t.Fatalf("Load: %+v %v", l, err)
	}
	if latest, err := Load(h, Latest); err != nil || latest.ID != s.ID {
		t.Fatalf("latest: %v %v", latest.ID, err)
	}
}

func TestIDCollisionAndList(t *testing.T) {
	h, _ := env(t)
	a, err := Create(h, "same")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Create(h, "same")
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatalf("collision: both %s", a.ID)
	}
	// a leftover temp dir from a crash is ignored
	os.MkdirAll(filepath.Join(filepath.Dir(a.Dir), ".tmp-123", "files"), 0o700)
	ss, err := List(h)
	if err != nil || len(ss) != 2 || ss[0].ID != b.ID {
		t.Fatalf("list: %v %v", ss, err)
	}
	for _, bad := range []string{"../x", "a/b", ".hidden", "..", ""} {
		if _, err := Load(h, bad); err == nil {
			t.Errorf("Load(%q) accepted", bad)
		}
	}
}

func TestCredentialsNeverCapturedRestoredOrDeleted(t *testing.T) {
	h, home := env(t)
	s, err := Create(h, "")
	if err != nil {
		t.Fatal(err)
	}
	stored := tree(t, s.Dir)
	for k, v := range stored {
		if strings.Contains(k, "credentials") || strings.Contains(v, "SECRET") || strings.Contains(k, "projects") {
			t.Fatalf("captured %s", k)
		}
	}
	// Tamper: plant credentials into the stored set + manifest.
	planted := ".claude/rules/x/.credentials.json"
	os.WriteFile(s.FilePath(planted), []byte("EVIL"), 0o600)
	s.Entries = append(s.Entries, Entry{Path: planted, SHA256: HashBytes([]byte("EVIL")), Size: 4, Mode: 0o600},
		Entry{Path: ".bashrc", SHA256: HashBytes([]byte("EVIL")), Size: 4, Mode: 0o600})
	os.WriteFile(filepath.Join(s.Dir, ".bashrc"), []byte("EVIL"), 0o600)
	b, _ := json.Marshal(s.Manifest)
	os.WriteFile(filepath.Join(s.Dir, "manifest.json"), b, 0o600)
	put(t, home, ".claude/rules/x/b.md", "changed\n", 0o644)
	r, err := Restore(h, s.ID, Options{Exact: true})
	if err != nil {
		t.Fatal(err)
	}
	if read(t, home, planted) != "SECRET-NESTED" || read(t, home, ".claude/.credentials.json") != "SECRET-TOP" {
		t.Fatal("credentials were written or deleted")
	}
	if _, err := os.Stat(filepath.Join(home, ".bashrc")); err == nil {
		t.Fatal("out-of-scope entry written")
	}
	skips := 0
	for _, a := range r.Actions {
		if a.Op == OpSkip {
			skips++
		}
		if a.Op == OpDelete {
			t.Errorf("exact deleted %s", a.Path)
		}
	}
	if skips != 2 || read(t, home, ".claude/rules/x/b.md") != "rule b\n" {
		t.Fatalf("actions %+v", r.Actions)
	}
	if read(t, home, ".claude/projects/p/s.jsonl") != "volatile" {
		t.Fatal("volatile dir touched")
	}
	// The pre-restore snapshot must not contain the credentials either.
	pre, err := Load(h, r.Pre)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range pre.Entries {
		if strings.Contains(e.Path, "credentials") {
			t.Fatalf("pre-restore captured %s", e.Path)
		}
	}
}

func TestManifestPathTraversalRejected(t *testing.T) {
	h, _ := env(t)
	s, _ := Create(h, "")
	s.Entries = append(s.Entries, Entry{Path: "../../escape", SHA256: "x", Size: 1, Mode: 0o644})
	b, _ := json.Marshal(s.Manifest)
	os.WriteFile(filepath.Join(s.Dir, "manifest.json"), b, 0o600)
	if _, err := Load(h, s.ID); err == nil || !strings.Contains(err.Error(), "invalid entry path") {
		t.Fatalf("traversal accepted: %v", err)
	}
}

func TestRestoreExactUndo(t *testing.T) {
	h, home := env(t)
	before := tree(t, home)
	s, err := Create(h, "base")
	if err != nil {
		t.Fatal(err)
	}
	put(t, home, ".claude/CLAUDE.md", "line1\nCHANGED\nline3\n", 0o644)
	put(t, home, ".claude/rules/new.md", "new\n", 0o644)
	os.Remove(filepath.Join(home, ".claude/rules/a.md"))
	os.Chmod(filepath.Join(home, ".claude/commands/run.sh"), 0o644)
	changed := tree(t, home)

	// non-exact keeps new.md; exact removes it
	r, err := Restore(h, s.ID, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Pre == "" || r.Changes() != 3 || read(t, home, ".claude/rules/new.md") != "new\n" {
		t.Fatalf("non-exact: %+v", r)
	}
	r, err = Restore(h, s.ID, Options{Exact: true})
	if err != nil {
		t.Fatal(err)
	}
	sameTree(t, "after exact restore", tree(t, home), before)
	if !strings.Contains(r.UndoHint(), "--exact") || !strings.Contains(r.UndoHint(), r.Pre) {
		t.Fatalf("undo hint %q", r.UndoHint())
	}
	// nothing to change: no extra snapshot
	n := len(must(List(h)))
	if r, err = Restore(h, s.ID, Options{Exact: true}); err != nil || r.Changes() != 0 || r.Pre != "" {
		t.Fatalf("idempotent restore: %+v %v", r, err)
	}
	if len(must(List(h))) != n {
		t.Fatal("no-op restore created a snapshot")
	}
	// undo the first (non-exact) restore exactly -> back to the changed state
	first := must(List(h))
	var pre1 string
	for _, x := range first {
		if strings.HasSuffix(x.ID, "pre-restore") {
			pre1 = x.ID // oldest pre-restore last in newest-first order
		}
	}
	if _, err := Restore(h, pre1, Options{Exact: true}); err != nil {
		t.Fatal(err)
	}
	sameTree(t, "after undo", tree(t, home), changed)
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestDryRunChangesNothing(t *testing.T) {
	h, home := env(t)
	s, _ := Create(h, "")
	put(t, home, ".claude/CLAUDE.md", "different\n", 0o644)
	put(t, home, ".claude/rules/extra.md", "x\n", 0o644)
	data, _ := DataDir()
	hb, db := tree(t, home), tree(t, data)
	r, err := Restore(h, s.ID, Options{DryRun: true, Exact: true})
	if err != nil {
		t.Fatal(err)
	}
	if !r.DryRun || r.Pre != "" || r.Changes() != 2 {
		t.Fatalf("plan %+v", r)
	}
	sameTree(t, "home", tree(t, home), hb)
	sameTree(t, "data", tree(t, data), db)
}

func TestAtomicWriteKeepsMode(t *testing.T) {
	h, home := env(t)
	s, _ := Create(h, "")
	// flip modes and content; restore must bring back 0600 / 0755
	put(t, home, ".claude/settings.json", "{}", 0o644)
	put(t, home, ".claude/commands/run.sh", "#!/bin/sh\n", 0o600)
	if _, err := Restore(h, s.ID, Options{}); err != nil {
		t.Fatal(err)
	}
	for rel, m := range map[string]fs.FileMode{".claude/settings.json": 0o600, ".claude/commands/run.sh": 0o755} {
		fi, _ := os.Stat(filepath.Join(home, rel))
		if fi.Mode().Perm() != m {
			t.Errorf("%s: %v, want %v", rel, fi.Mode().Perm(), m)
		}
	}
	if !strings.HasPrefix(read(t, home, ".claude/commands/run.sh"), "#!/bin/sh\necho hi") {
		t.Fatal("content not restored")
	}
	if left, _ := filepath.Glob(filepath.Join(home, ".claude", "*", ".agentic-*")); len(left) > 0 {
		t.Fatalf("temp files left: %v", left)
	}
	p := filepath.Join(t.TempDir(), "f")
	for _, m := range []fs.FileMode{0o600, 0o755} {
		if err := WriteFileAtomic(p, []byte("x"), m); err != nil {
			t.Fatal(err)
		}
		if fi, _ := os.Stat(p); fi.Mode().Perm() != m {
			t.Errorf("WriteFileAtomic: %v want %v", fi.Mode().Perm(), m)
		}
	}
}

func TestCorruptStoreRefused(t *testing.T) {
	h, home := env(t)
	s, _ := Create(h, "")
	os.WriteFile(s.FilePath(".claude/CLAUDE.md"), []byte("tampered"), 0o600)
	put(t, home, ".claude/rules/a.md", "live edit\n", 0o644)
	n := len(must(List(h)))
	if _, err := Restore(h, s.ID, Options{}); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("corrupt store accepted: %v", err)
	}
	if read(t, home, ".claude/rules/a.md") != "live edit\n" || len(must(List(h))) != n {
		t.Fatal("refused restore still changed something")
	}
}

func TestSymlinksNeverFollowed(t *testing.T) {
	h, home := env(t)
	ext := t.TempDir()
	put(t, ext, "SKILL.md", "external\n", 0o644)
	os.MkdirAll(filepath.Join(home, ".claude/skills"), 0o755)
	if err := os.Symlink(ext, filepath.Join(home, ".claude/skills/linked")); err != nil {
		t.Fatal(err)
	}
	s, _ := Create(h, "")
	var link *Entry
	for i, e := range s.Entries {
		if e.Path == ".claude/skills/linked" {
			link = &s.Entries[i]
		}
	}
	if link == nil || link.Link != ext || link.SHA256 != "" {
		t.Fatalf("link entry %+v", link)
	}
	// repoint + replace with a dir of files is a conflict; repoint is fine
	os.Remove(filepath.Join(home, ".claude/skills/linked"))
	os.Symlink(t.TempDir(), filepath.Join(home, ".claude/skills/linked"))
	if _, err := Restore(h, s.ID, Options{}); err != nil {
		t.Fatal(err)
	}
	if l, _ := os.Readlink(filepath.Join(home, ".claude/skills/linked")); l != ext {
		t.Fatalf("link not restored: %s", l)
	}
	// a snapshot file under a path that is now a symlink must not be written through it
	os.RemoveAll(filepath.Join(home, ".claude/rules"))
	os.Symlink(ext, filepath.Join(home, ".claude/rules"))
	if _, err := Restore(h, s.ID, Options{}); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("wrote through a symlink: %v", err)
	}
	if read(t, ext, "SKILL.md") != "external\n" {
		t.Fatal("link target modified")
	}
	if _, err := os.Stat(filepath.Join(ext, "a.md")); err == nil {
		t.Fatal("file written into the link target")
	}
}

func TestDiff(t *testing.T) {
	h, home := env(t)
	s, _ := Create(h, "")
	put(t, home, ".claude/CLAUDE.md", "line1\nline2 edited\nline3\n", 0o644)
	put(t, home, ".claude/rules/new.md", "n\n", 0o644)
	os.Remove(filepath.Join(home, ".claude/rules/a.md"))
	os.Chmod(filepath.Join(home, ".claude/commands/run.sh"), 0o700)
	put(t, home, ".claude/settings.json", `{"env":{"ANTHROPIC_API_KEY":"sk-ant-bbbbbbbbbbbbbbbb"}}`, 0o600)
	d, err := Diff(h, s.ID, Live)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range d.Changes {
		got[c.Path] = c.Status + "/" + c.What
		if c.Path == ".claude/CLAUDE.md" && !strings.Contains(c.Diff, "-line2\n+line2 edited\n") {
			t.Errorf("diff:\n%s", c.Diff)
		}
		if strings.Contains(c.Diff, "sk-ant") {
			t.Errorf("secret leaked in diff: %s", c.Diff)
		}
		if c.Path == ".claude/settings.json" && c.Note != "only redacted values differ" {
			t.Errorf("settings note %q", c.Note)
		}
	}
	want := map[string]string{".claude/CLAUDE.md": "changed/content", ".claude/rules/new.md": "added/",
		".claude/rules/a.md": "removed/", ".claude/commands/run.sh": "changed/mode", ".claude/settings.json": "changed/content"}
	if len(got) != len(want) {
		t.Fatalf("changes %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %s, want %s", k, got[k], v)
		}
	}
	if d.Unchanged != 1 {
		t.Errorf("unchanged %d", d.Unchanged)
	}
}

func TestUnified(t *testing.T) {
	for _, c := range []struct{ a, b, want string }{
		{"a\nb\nc\n", "a\nb\nc\n", ""},
		{"a\nb\nc\n", "a\nX\nc\n", "--- A\n+++ B\n@@ -1,3 +1,3 @@\n a\n-b\n+X\n c\n"},
		{"", "new\n", "--- A\n+++ B\n@@ -0,0 +1,1 @@\n+new\n"},
		{"1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n", "1\nx\n3\n4\n5\n6\n7\n8\ny\n10\n", // gap 6 = 2*ctx: one hunk
			"--- A\n+++ B\n@@ -1,10 +1,10 @@\n 1\n-2\n+x\n 3\n 4\n 5\n 6\n 7\n 8\n-9\n+y\n 10\n"},
		{"1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n", "1\nx\n3\n4\n5\n6\n7\n8\n9\ny\n11\n12\n", // gap 7: two hunks
			"--- A\n+++ B\n@@ -1,5 +1,5 @@\n 1\n-2\n+x\n 3\n 4\n 5\n@@ -7,6 +7,6 @@\n 7\n 8\n 9\n-10\n+y\n 11\n 12\n"},
	} {
		if got := Unified("A", "B", c.a, c.b, 3); got != c.want {
			t.Errorf("Unified(%q,%q) =\n%s\nwant\n%s", c.a, c.b, got, c.want)
		}
	}
}

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		`"ANTHROPIC_API_KEY": "abc123def"`:   `"ANTHROPIC_API_KEY": "<redacted>"`,
		`"GITHUB_TOKEN":"ghp_x"`:             `"GITHUB_TOKEN":"<redacted>"`,
		`"MAX_OUTPUT_TOKENS": "32000"`:       `"MAX_OUTPUT_TOKENS": "32000"`,
		`"key": "ctrl+s"`:                    `"key": "ctrl+s"`,
		"export OPENAI_API_KEY=sk-123":       "export OPENAI_API_KEY=<redacted>",
		"plain sk-ant-api03-abcdefghij text": "plain <redacted> text",
		"nothing here":                       "nothing here",
		"Token budget: tight":                "Token budget: tight",
		"Keyboard: ctrl+s":                   "Keyboard: ctrl+s",
		"api_key: abc":                       "api_key: <redacted>",
		"a task-abcdefghijklmnopqrstuvwxyz":  "a task-abcdefghijklmnopqrstuvwxyz",
	} {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrune(t *testing.T) {
	h, _ := env(t)
	for i := 0; i < 4; i++ {
		if _, err := Create(h, "p"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Prune(h, 0); err == nil {
		t.Fatal("keep 0 accepted")
	}
	all := must(List(h))
	gone, err := Prune(h, 2)
	if err != nil || len(gone) != 2 || gone[0] != all[2].ID {
		t.Fatalf("prune %v %v", gone, err)
	}
	left := must(List(h))
	if len(left) != 2 || left[0].ID != all[0].ID {
		t.Fatalf("left %v", left)
	}
}
