package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
	"github.com/Szmelc-INC/Agentic-101/internal/profile"
	"github.com/Szmelc-INC/Agentic-101/internal/snapshot"
)

func writeHome(t *testing.T, home, rel, body string) {
	t.Helper()
	p := filepath.Join(home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// profilesFixture: claude-code with profiles clean + work (work active, live
// edited after, one snapshot), codex with one profile, gemini detected only.
// HOME, XDG_DATA_HOME and PATH are temp dirs: nothing real is read or written.
func profilesFixture(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	cc, _ := harness.Get("claude-code")
	cx, _ := harness.Get("codex")
	writeHome(t, home, ".claude/settings.json", `{"model":"a"}`+"\n")
	writeHome(t, home, ".claude/CLAUDE.md", "rules\n")
	if _, err := profile.New(cc, "clean", "live"); err != nil {
		t.Fatal(err)
	}
	writeHome(t, home, ".claude/settings.json", `{"model":"b"}`+"\n")
	if _, err := profile.New(cc, "work", "live"); err != nil {
		t.Fatal(err)
	}
	if _, err := profile.Use(cc, "work", snapshot.Options{}); err != nil { // marks work active
		t.Fatal(err)
	}
	if _, err := snapshot.Create(cc, "t"); err != nil {
		t.Fatal(err)
	}
	writeHome(t, home, ".claude/settings.json", `{"model":"c"}`+"\n") // live drifts from work
	writeHome(t, home, ".codex/config.toml", "model = \"x\"\n")
	if _, err := profile.New(cx, "cx", "live"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".gemini"), 0o755); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestProfilesScreen(t *testing.T) {
	profilesFixture(t)
	m := newModel(t, fixture(t))
	m = send(t, m, typ("3")...)
	v := view(m)
	want(t, v, "[3] Profiles", "HARNESS", "PROFILE", "FILES", "LAST SNAPSHOT",
		"claude-code", "clean", "work", "codex", "cx", "* = active", "gemini-cli: no profiles yet", "-H gemini-cli")
	notWant(t, v, "Not built yet")
	// the active profile row carries the star, the other does not
	for _, l := range strings.Split(v, "\n") {
		switch {
		case strings.Contains(l, " work "):
			if !strings.Contains(l, "*") || !strings.Contains(l, "ago") {
				t.Errorf("active profile row: %q", l)
			}
		case strings.Contains(l, " clean "):
			if strings.Contains(l, "*") {
				t.Errorf("inactive profile marked: %q", l)
			}
		}
		if len([]rune(l)) > 100 {
			t.Errorf("line wider than the screen: %q", l)
		}
	}
}

func TestProfilesUseHint(t *testing.T) {
	home := profilesFixture(t)
	m := newModel(t, fixture(t))
	m = send(t, m, typ("3u")...) // cursor on claude-code/clean (rows sort by name)
	v := view(m)
	want(t, v, "agentic profile use clean", "--dry-run", "never writes your config")
	notWant(t, v, "-H claude-code")
	m = send(t, m, typ("jju")...) // third row: the codex profile needs -H
	want(t, view(m), "agentic profile use cx -H codex")
	b, _ := os.ReadFile(filepath.Join(home, ".claude/settings.json"))
	if !strings.Contains(string(b), `"c"`) {
		t.Fatalf("u must not apply a profile; settings = %s", b)
	}
	if got := UseCommand("claude-code", "p"); got != "agentic profile use p" {
		t.Errorf("UseCommand = %q", got)
	}
}

func TestProfilesDiffPane(t *testing.T) {
	profilesFixture(t)
	m := newModel(t, fixture(t))
	m = send(t, m, typ("3jd")...) // work vs live
	v := view(m)
	want(t, v, "diff claude-code/work", "-> live", ".claude/settings.json", `-{"model":"b"}`, `+{"model":"c"}`, "lines 1-")
	notWant(t, v, "LAST SNAPSHOT")
	m = send(t, m, typ("j")...) // scroll must not break
	want(t, view(m), "lines ")
	m = send(t, m, key(tea.KeyEsc))
	want(t, view(m), "LAST SNAPSHOT", "* = active")
	m = send(t, m, typ("kd")...)
	want(t, view(m), "diff claude-code/clean")
}

func TestProfilesFilterAndEmpty(t *testing.T) {
	profilesFixture(t)
	m := newModel(t, fixture(t))
	m = send(t, m, typ("3/wor")...)
	m = send(t, m, key(tea.KeyEnter))
	v := view(m)
	want(t, v, "work")
	notWant(t, v, " clean ")

	// nothing detected and no profiles: a helpful line, no crash
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	m = newModel(t, fixture(t))
	m = send(t, m, typ("3")...)
	want(t, view(m), "no harness detected")
}
