package profile

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
	"github.com/Szmelc-INC/Agentic-101/internal/snapshot"
)

// TestMain points HOME and XDG_DATA_HOME at temp dirs so no test can ever
// touch the real ~/.claude, even one that forgets t.Setenv.
func TestMain(m *testing.M) {
	d, err := os.MkdirTemp("", "profile-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", filepath.Join(d, "home"))
	os.Setenv("XDG_DATA_HOME", filepath.Join(d, "data"))
	code := m.Run()
	os.RemoveAll(d)
	os.Exit(code)
}

func env(t *testing.T) (harness.Harness, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	put(t, home, ".claude/settings.json", `{"model":"opus"}`, 0o600)
	put(t, home, ".claude/CLAUDE.md", "original\n", 0o644)
	put(t, home, ".claude/rules/a.md", "rule a\n", 0o644)
	put(t, home, ".claude/agents/rev.md", "reviewer\n", 0o644)
	put(t, home, ".claude/.credentials.json", "SECRET", 0o600)
	put(t, home, ".claude/rules/x/.credentials.json", "SECRET2", 0o600)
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
	os.Chmod(p, mode)
}

func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		fi, _ := os.Lstat(p)
		if fi.IsDir() {
			out[rel] = "dir"
			return nil
		}
		b, _ := os.ReadFile(p)
		out[rel] = fi.Mode().Perm().String() + ":" + string(b)
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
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

// live -> snapshot -> profile new -> change live -> profile use -> assert ->
// restore pre-profile (exact) -> assert original, byte for byte.
func TestRoundTrip(t *testing.T) {
	h, home := env(t)
	original := tree(t, home)
	base, err := snapshot.Create(h, "base")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(h, "work", base.ID); err != nil {
		t.Fatal(err)
	}
	// edit a "personal" profile into live and save it too
	put(t, home, ".claude/CLAUDE.md", "personal\n", 0o644)
	put(t, home, ".claude/rules/fun.md", "fun\n", 0o644)
	os.Remove(filepath.Join(home, ".claude/agents/rev.md"))
	os.Chmod(filepath.Join(home, ".claude/settings.json"), 0o644)
	if _, err := New(h, "personal", ""); err != nil {
		t.Fatal(err)
	}
	personal := tree(t, home)

	r, err := Use(h, "work", snapshot.Options{Exact: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(r.Pre, "pre-profile-work") || r.Changes() != 4 {
		t.Fatalf("use: %+v", r)
	}
	sameTree(t, "after use work", tree(t, home), original)
	if a, _ := Active(h); a != "work" {
		t.Fatalf("active %q", a)
	}

	// undo the switch: exact restore of the pre-profile snapshot
	if _, err := snapshot.Restore(h, r.Pre, snapshot.Options{Exact: true}); err != nil {
		t.Fatal(err)
	}
	sameTree(t, "after undo", tree(t, home), personal)

	// switch to personal and back to work; credentials never move
	if _, err := Use(h, "personal", snapshot.Options{Exact: true}); err != nil {
		t.Fatal(err)
	}
	sameTree(t, "after use personal", tree(t, home), personal)
	if _, err := Use(h, "work", snapshot.Options{Exact: true}); err != nil {
		t.Fatal(err)
	}
	sameTree(t, "after use work again", tree(t, home), original)

	d, err := Diff(h, "work", "personal")
	if err != nil {
		t.Fatal(err)
	}
	if add, rm, ch := d.Count(); add != 1 || rm != 1 || ch != 2 {
		t.Fatalf("diff work->personal: %+v", d.Changes)
	}
	if d, err = Diff(h, "work", ""); err != nil || len(d.Changes) != 0 {
		t.Fatalf("work vs live after use: %+v %v", d.Changes, err)
	}
}

func TestUseDryRunChangesNothing(t *testing.T) {
	h, home := env(t)
	if _, err := New(h, "p", ""); err != nil {
		t.Fatal(err)
	}
	put(t, home, ".claude/CLAUDE.md", "edited\n", 0o644)
	data, _ := snapshot.DataDir()
	hb, db := tree(t, home), tree(t, data)
	r, err := Use(h, "p", snapshot.Options{DryRun: true, Exact: true})
	if err != nil {
		t.Fatal(err)
	}
	if !r.DryRun || r.Pre != "" || r.Changes() != 1 || r.Actions[0].Path != ".claude/CLAUDE.md" {
		t.Fatalf("plan %+v", r)
	}
	sameTree(t, "home", tree(t, home), hb)
	sameTree(t, "data", tree(t, data), db)
	if a, _ := Active(h); a != "" {
		t.Fatalf("dry run set active %q", a)
	}
}

func TestDeleteActiveRefused(t *testing.T) {
	h, _ := env(t)
	if _, err := New(h, "a", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := New(h, "a", ""); err == nil {
		t.Fatal("existing profile overwritten")
	}
	if _, err := Use(h, "a", snapshot.Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Delete(h, "a", false); err == nil || !strings.Contains(err.Error(), "active") {
		t.Fatalf("active delete: %v", err)
	}
	if _, err := Show(h, "a"); err != nil {
		t.Fatal("refused delete removed the profile")
	}
	keep, err := Delete(h, "a", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Show(h, "a"); err == nil {
		t.Fatal("profile still there")
	}
	if a, _ := Active(h); a != "" {
		t.Fatalf("active still %q", a)
	}
	// the kept snapshot brings it back
	p, err := New(h, "a", keep)
	if err != nil || len(p.Entries) != 4 || p.Source != "snapshot:"+keep {
		t.Fatalf("restore deleted profile: %+v %v", p, err)
	}
	for _, bad := range []string{"../x", "a/b", ".x", "", "active", "live", "latest"} {
		if _, err := New(h, bad, ""); err == nil {
			t.Errorf("New(%q) accepted", bad)
		}
	}
}

func TestListAndFromProfile(t *testing.T) {
	h, _ := env(t)
	New(h, "b", "")
	if _, err := New(h, "a", "profile:b"); err != nil {
		t.Fatal(err)
	}
	ps, err := List(h)
	if err != nil || len(ps) != 2 || ps[0].ID != "a" || ps[0].Source != "profile:b" {
		t.Fatalf("list %+v %v", ps, err)
	}
	for _, p := range ps {
		for _, e := range p.Entries {
			if strings.Contains(e.Path, "credentials") {
				t.Fatalf("profile captured %s", e.Path)
			}
		}
	}
}
