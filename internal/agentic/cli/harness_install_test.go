package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeBin puts an executable named name on a fresh PATH (plus any earlier ones).
func fakeBins(t *testing.T, names ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\necho \"$0 9.9.9\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

// stubRunner records executed lines and never runs anything.
func stubRunner(t *testing.T) *[]string {
	t.Helper()
	var ran []string
	old := runShell
	runShell = func(_ context.Context, line string, _, _ io.Writer) error { ran = append(ran, line); return nil }
	t.Cleanup(func() { runShell = old })
	return &ran
}

func TestHarnessInstallPrintsByDefault(t *testing.T) {
	tempClaude(t)
	fakeBins(t, "npm", "curl")
	ran := stubRunner(t)
	out := run(t, "harness", "install", "codex")
	if !strings.Contains(out, "npm install -g @openai/codex") || !strings.Contains(out, "add --yes") || len(*ran) != 0 {
		t.Fatalf("print mode:\n%s ran=%v", out, *ran)
	}
	// --dry-run beats --yes
	out = run(t, "harness", "install", "codex", "--yes", "--dry-run")
	if len(*ran) != 0 || !strings.Contains(out, "dry run") {
		t.Fatalf("dry-run executed: %v\n%s", *ran, out)
	}
}

func TestHarnessInstallYes(t *testing.T) {
	tempClaude(t)
	fakeBins(t, "brew")
	ran := stubRunner(t)
	var p installPlan
	if err := json.Unmarshal([]byte(run(t, "harness", "install", "gemini-cli", "--yes", "--json")), &p); err != nil {
		t.Fatal(err)
	}
	if !p.Executed || p.Method != "brew" || len(*ran) != 1 || (*ran)[0] != "brew install gemini-cli" {
		t.Fatalf("plan=%+v ran=%v", p, *ran)
	}
	for _, line := range *ran {
		if strings.Contains(line, "sudo") {
			t.Fatal("sudo in install command")
		}
	}
}

func TestHarnessInstallGuards(t *testing.T) {
	tempClaude(t)
	fakeBins(t, "npm", "gemini")
	ran := stubRunner(t)
	// already installed: --yes alone does nothing, --force runs
	out := run(t, "harness", "install", "gemini-cli", "--yes")
	if len(*ran) != 0 || !strings.Contains(out, "already on PATH") {
		t.Fatalf("installed guard: %v\n%s", *ran, out)
	}
	run(t, "harness", "install", "gemini-cli", "--yes", "--force")
	if len(*ran) != 1 {
		t.Fatalf("--force: %v", *ran)
	}
	// unknown harness / method, and a method whose tool is missing
	if _, err := runErr(t, "harness", "install", "nope"); err == nil {
		t.Error("unknown harness accepted")
	}
	if _, err := runErr(t, "harness", "install", "codex", "--method", "snap"); err == nil {
		t.Error("unknown method accepted")
	}
	if _, err := runErr(t, "harness", "install", "codex", "--method", "brew", "--yes"); err == nil || len(*ran) != 1 {
		t.Errorf("missing tool must fail without running: %v %v", err, *ran)
	}
	// nothing available: prints the methods, exit 0
	t.Setenv("PATH", t.TempDir())
	out = run(t, "harness", "install", "aider")
	if !strings.Contains(out, "no method available") || !strings.Contains(out, "aider-install") {
		t.Fatalf("no tools:\n%s", out)
	}
}

func TestHarnessInfo(t *testing.T) {
	tempClaude(t)
	fakeBins(t, "claude")
	old := binVersion
	binVersion = func(bin string) (string, error) { return "9.9.9 (Claude Code)", nil }
	t.Cleanup(func() { binVersion = old })
	var d harnessDetail
	if err := json.Unmarshal([]byte(run(t, "harness", "info", "claude-code", "--json")), &d); err != nil {
		t.Fatal(err)
	}
	if d.Name != "claude-code" || !d.Detected || d.Version != "9.9.9 (Claude Code)" || d.Bin != "claude" ||
		d.BinPath == "" || len(d.Install) == 0 || d.Files != 3 || d.Docs == "" {
		t.Fatalf("%+v", d)
	}
	out := run(t, "harness", "info", "codex")
	if !strings.Contains(out, "not on PATH") || !strings.Contains(out, "~/.codex/config.toml") || !strings.Contains(out, "never captured") {
		t.Fatalf("info text:\n%s", out)
	}
	if _, err := runErr(t, "harness", "info", "nope"); err == nil {
		t.Error("unknown harness accepted")
	}
}

func TestBinVersionTimeout(t *testing.T) {
	dir := t.TempDir()
	slow := filepath.Join(dir, "slow")
	os.WriteFile(slow, []byte("#!/bin/sh\nsleep 10\n"), 0o755)
	v, err := binVersion(slow)
	if err == nil || !strings.Contains(err.Error(), "timed out") || v != "" {
		t.Fatalf("v=%q err=%v", v, err)
	}
}
