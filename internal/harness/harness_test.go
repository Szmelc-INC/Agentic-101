package harness

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain points HOME and XDG_DATA_HOME at temp dirs so no test can ever
// touch the real ~/.claude, even one that forgets t.Setenv.
func TestMain(m *testing.M) {
	d, err := os.MkdirTemp("", "harness-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", filepath.Join(d, "home"))
	os.Setenv("XDG_DATA_HOME", filepath.Join(d, "data"))
	code := m.Run()
	os.RemoveAll(d)
	os.Exit(code)
}

func cc(t *testing.T) Harness {
	t.Helper()
	h, err := Get("claude-code")
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestExcluded(t *testing.T) {
	h := cc(t)
	for rel, want := range map[string]bool{
		".claude/settings.json":                    false,
		".claude/rules/colors.md":                  false,
		".claude/keybindings.json":                 false,
		".claude/.credentials.json":                true,
		".claude/rules/x/.credentials.json":        true,
		".claude/rules/x/.CREDENTIALS.json":        true,
		".claude/rules/my-credentials.txt":         true,
		".claude/skills/s/server.key":              true,
		".claude/skills/s/.env":                    true,
		".claude/skills/s/.env.local":              true,
		".claude/projects/p/x.jsonl":               true,
		".claude/plugins/cache/a/b":                true,
		".claude/plugins/marketplaces/m/x.json":    true,
		".claude/plugins/installed_plugins.json":   false,
		".claude/skills/s/cache/blob":              true,
		".claude/history.jsonl":                    true,
		".claude/todos/t.json":                     true,
		".claude/shell-snapshots/s.sh":             true,
		".claude/statsig/x":                        true,
		".claude/ide/1.lock":                       true,
		".claude/jobs/j":                           true,
		".claude/debug/log.txt":                    true,
		".claude/skills/keyboard/SKILL.md":         false,
		".claude/commands/env-setup.md":            false,
		".claude/skills/projects-helper/SKILL.md":  false,
		".claude/agents/plugins-cache-reviewer.md": false,
	} {
		if got := h.Excluded(rel); got != want {
			t.Errorf("Excluded(%q) = %v, want %v", rel, got, want)
		}
	}
	h.Exclude = []string{"*.bak"}
	if !h.Excluded(".claude/rules/a.md.bak") || h.Excluded(".claude/rules/a.md") {
		t.Error("harness Exclude globs not applied")
	}
}

func TestInScope(t *testing.T) {
	h := cc(t)
	for rel, want := range map[string]bool{
		".claude/settings.json":                  true,
		".claude/rules":                          true,
		".claude/rules/a/b.md":                   true,
		".claude/settings.json.bak":              false,
		".claude/rulesx/a.md":                    false,
		".claude/.credentials.json":              false,
		".claude/rules/x/.credentials.json":      false,
		".bashrc":                                false,
		"../.bashrc":                             false,
		".claude/rules/../../.bashrc":            false,
		"/etc/passwd":                            false,
		"":                                       false,
		".claude/rules/./a.md":                   false,
		".claude/plugins/installed_plugins.json": true,
		".claude/plugins/other.json":             false,
	} {
		if got := h.InScope(rel); got != want {
			t.Errorf("InScope(%q) = %v, want %v", rel, got, want)
		}
	}
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFiles(t *testing.T) {
	home := t.TempDir()
	c := filepath.Join(home, ".claude")
	write(t, filepath.Join(c, "settings.json"), "{}")
	write(t, filepath.Join(c, ".credentials.json"), "SECRET")
	write(t, filepath.Join(c, "rules", "a.md"), "a")
	write(t, filepath.Join(c, "rules", "x", ".credentials.json"), "SECRET")
	write(t, filepath.Join(c, "rules", "x", "b.md"), "b")
	write(t, filepath.Join(c, "projects", "p", "s.jsonl"), "big")
	write(t, filepath.Join(c, "skills", "s", "cache", "c"), "c")
	write(t, filepath.Join(home, "ext", "SKILL.md"), "ext")
	if err := os.Symlink(filepath.Join(home, "ext"), filepath.Join(c, "skills", "linked")); err != nil {
		t.Fatal(err)
	}
	files, err := cc(t).Files(home)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.Rel)
		if f.Rel == ".claude/skills/linked" && (!f.IsLink() || f.Link != filepath.Join(home, "ext")) {
			t.Errorf("symlinked dir must be a link entry: %+v", f)
		}
	}
	want := []string{".claude/rules/a.md", ".claude/rules/x/b.md", ".claude/settings.json", ".claude/skills/linked"}
	if len(got) != len(want) {
		t.Fatalf("files %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("files %v, want %v", got, want)
		}
	}
}

func TestDetect(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no `claude` binary
	home := t.TempDir()
	h := cc(t)
	if h.Detect(home) {
		t.Fatal("detected without ~/.claude or claude on PATH")
	}
	os.Mkdir(filepath.Join(home, ".claude"), 0o755)
	if !h.Detect(home) {
		t.Fatal("not detected with ~/.claude")
	}
	if _, err := Get("nope"); err == nil {
		t.Fatal("Get(nope) should fail")
	}
}
