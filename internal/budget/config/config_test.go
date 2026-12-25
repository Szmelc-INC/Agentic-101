package config

import (
	"os"
	"path/filepath"
	"testing"
)

func xdg(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME",
		"CLAUDE_BUDGET_WEBHOOK", "CLAUDE_BUDGET_PING_USER"} {
		t.Setenv(k, "")
	}
	return dir
}

func touch(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNewPathsWhenNothingExists(t *testing.T) {
	h := xdg(t)
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(h, ".local/share/claude-budget/snapshots.jsonl"); c.Snapshots != want {
		t.Errorf("snapshots = %s, want %s", c.Snapshots, want)
	}
	if want := filepath.Join(h, ".config/claude-budget/config.json"); Path() != want {
		t.Errorf("Path = %s, want %s", Path(), want)
	}
	if want := filepath.Join(h, ".cache/claude-budget/probe.json"); c.ProbeCache != want {
		t.Errorf("probe cache = %s", c.ProbeCache)
	}
	if c.Source != "auto" || c.Plan != DefaultPlan() {
		t.Errorf("defaults: %+v", c)
	}
}

func TestLegacyFallback(t *testing.T) {
	h := xdg(t)
	oldSnaps := filepath.Join(h, ".local/state/szmelc-budget/snapshots.jsonl")
	oldState := filepath.Join(h, ".local/state/szmelc-budget/watch-state.json")
	oldCfg := filepath.Join(h, ".config/szmelc-budget/config.json")
	touch(t, oldSnaps, "")
	touch(t, oldState, "{}")
	touch(t, oldCfg, `{"h5_lean": 77}`)
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if c.Snapshots != oldSnaps || c.H5Lean != 77 || Path() != oldCfg {
		t.Errorf("legacy not used: %s %v %s", c.Snapshots, c.H5Lean, Path())
	}
	if c.StateReadPath() != oldState {
		t.Errorf("state read = %s", c.StateReadPath())
	}
	if c.StateFile != filepath.Join(h, ".local/share/claude-budget/watch-state.json") {
		t.Errorf("state write = %s", c.StateFile)
	}
	// Once the new files exist they win.
	touch(t, filepath.Join(h, ".local/share/claude-budget/snapshots.jsonl"), "")
	touch(t, c.StateFile, "{}")
	c2, _ := Load("")
	if c2.Snapshots == oldSnaps || c2.StateReadPath() != c2.StateFile {
		t.Errorf("new files ignored: %s %s", c2.Snapshots, c2.StateReadPath())
	}
}

func TestEnvOverrides(t *testing.T) {
	xdg(t)
	t.Setenv("CLAUDE_BUDGET_WEBHOOK", "https://example.invalid/hook")
	c, _ := Load("")
	if c.WebhookURL != "https://example.invalid/hook" {
		t.Errorf("webhook env ignored: %q", c.WebhookURL)
	}
}
