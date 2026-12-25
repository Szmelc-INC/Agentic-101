package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Szmelc-INC/Agentic-101/internal/snapshot"
)

// tempClaude isolates HOME + XDG_DATA_HOME (never the real ~/.claude).
func tempClaude(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	for rel, s := range map[string]string{
		".claude/settings.json":             `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-ant-cccccccccccccccc"}}`,
		".claude/CLAUDE.md":                 "hello\n",
		".claude/rules/a.md":                "a\n",
		".claude/.credentials.json":         "SECRET",
		".claude/rules/x/.credentials.json": "SECRET",
	} {
		p := filepath.Join(home, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o600)
	}
	return home
}

func runErr(t *testing.T, args ...string) (string, error) {
	t.Helper()
	t.Setenv("NO_COLOR", "1")
	var out, errw bytes.Buffer
	root := NewRoot(&out, &errw)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestHarnessAndConfigCLI(t *testing.T) {
	tempClaude(t)
	var hs []harnessInfo
	if err := json.Unmarshal([]byte(run(t, "harness", "list", "--json")), &hs); err != nil || len(hs) == 0 {
		t.Fatalf("harness list: %+v %v", hs, err)
	}
	var cc harnessInfo
	for _, h := range hs {
		if h.Name == "claude-code" {
			cc = h
		} else if h.Detected {
			t.Fatalf("%s detected in a claude-only HOME", h.Name)
		}
	}
	if !cc.Detected || cc.Files != 3 {
		t.Fatalf("claude-code entry: %+v", cc)
	}
	if out := run(t, "harness", "detect"); strings.TrimSpace(out) != "claude-code" {
		t.Fatalf("detect: %q", out)
	}
	out := run(t, "config", "list", "claude-code")
	if strings.Contains(out, "credentials") || !strings.Contains(out, "~/.claude/rules/a.md") {
		t.Fatalf("config list:\n%s", out)
	}
	out = run(t, "config", "show", "settings.json")
	if strings.Contains(out, "sk-ant") || !strings.Contains(out, snapshot.Redacted) {
		t.Fatalf("config show leaked:\n%s", out)
	}
	for _, bad := range []string{".credentials.json", "rules/x/.credentials.json", "../.bashrc"} {
		if out, err := runErr(t, "config", "show", bad); err == nil || strings.Contains(out, "SECRET") {
			t.Fatalf("config show %s: %v %q", bad, err, out)
		}
	}
	if _, err := runErr(t, "config", "list", "nope"); err == nil {
		t.Fatal("unknown harness accepted")
	}
}

func TestSnapshotProfileCLI(t *testing.T) {
	home := tempClaude(t)
	var s snapSummary
	if err := json.Unmarshal([]byte(run(t, "snapshot", "create", "claude-code", "base", "--json")), &s); err != nil || s.Files != 3 {
		t.Fatalf("create: %+v %v", s, err)
	}
	run(t, "profile", "new", "work")
	os.WriteFile(filepath.Join(home, ".claude/CLAUDE.md"), []byte("edited\n"), 0o600)
	os.WriteFile(filepath.Join(home, ".claude/rules/b.md"), []byte("b\n"), 0o600)

	out := run(t, "config", "diff")
	for _, want := range []string{"~ .claude/CLAUDE.md", "-hello", "+edited", "+ .claude/rules/b.md", "1 added, 0 removed, 1 changed"} {
		if !strings.Contains(out, want) {
			t.Errorf("config diff missing %q:\n%s", want, out)
		}
	}
	var plan snapshot.Result
	if err := json.Unmarshal([]byte(run(t, "profile", "use", "work", "--dry-run", "--exact", "--json")), &plan); err != nil ||
		!plan.DryRun || plan.Changes() != 2 || plan.Pre != "" {
		t.Fatalf("dry run: %+v %v", plan, err)
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".claude/CLAUDE.md")); string(b) != "edited\n" {
		t.Fatal("dry run wrote")
	}
	out = run(t, "profile", "use", "work", "--exact")
	if !strings.Contains(out, "undo: agentic snapshot restore claude-code ") || !strings.Contains(out, "--exact") {
		t.Fatalf("use:\n%s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".claude/CLAUDE.md")); string(b) != "hello\n" {
		t.Fatal("use did not apply")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude/rules/b.md")); err == nil {
		t.Fatal("exact did not remove b.md")
	}
	if !strings.Contains(run(t, "profile", "list"), "*  work") {
		t.Fatal("active not marked")
	}
	if _, err := runErr(t, "profile", "delete", "work"); err == nil {
		t.Fatal("deleted the active profile")
	}
	if _, err := runErr(t, "snapshot", "restore"); err == nil {
		t.Fatal("restore without id accepted")
	}
	var list []snapSummary
	json.Unmarshal([]byte(run(t, "snapshot", "list", "--json")), &list)
	if len(list) != 2 || !strings.HasSuffix(list[0].ID, "pre-profile-work") {
		t.Fatalf("snapshot list: %+v", list)
	}
	out = run(t, "snapshot", "restore", list[0].ID, "--exact")
	if b, _ := os.ReadFile(filepath.Join(home, ".claude/rules/b.md")); string(b) != "b\n" {
		t.Fatalf("undo did not bring b.md back:\n%s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".claude/rules/x/.credentials.json")); string(b) != "SECRET" {
		t.Fatal("credentials touched")
	}
	out = run(t, "snapshot", "prune", "--keep", "1", "--dry-run")
	if !strings.Contains(out, "would remove 2 snapshots") {
		t.Fatalf("prune dry run:\n%s", out)
	}
}
