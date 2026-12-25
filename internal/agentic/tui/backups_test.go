package tui

import (
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Szmelc-INC/Agentic-101/internal/backup"
)

func TestBackupsScreen(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte("{}"), 0o600)

	m := newModel(t, fixture(t))
	m = send(t, m, typ("4")...)
	v := view(m)
	want(t, v, "Backups", "no backups yet")
	notWant(t, v, "Not built yet")

	sc, _ := backup.ParseScopes([]string{"harness"})
	old, err := backup.Run(sc, backup.RunOptions{Label: "old"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := backup.Run(sc, backup.RunOptions{Label: "tui"})
	if err != nil {
		t.Fatal(err)
	}
	m = send(t, m, reportMsg{fixture(t)})
	v = view(m)
	want(t, v, "ID", "SCOPES", b.ID, old.ID, "harness:claude-code", "agentic backup restore "+b.ID+" --to")

	// j selects the older one; v verifies it asynchronously.
	m = send(t, m, typ("j")...)
	want(t, view(m), "agentic backup restore "+old.ID)
	nm, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	m = nm.(Model)
	want(t, view(m), "checking…")
	if cmd == nil {
		t.Fatal("v returned no command")
	}
	m = send(t, m, cmd())
	v = view(m)
	want(t, v, "ok")
	notWant(t, v, "checking…", "FAILED")

	// A corrupted archive shows FAILED.
	os.WriteFile(b.Path, []byte("garbage"), 0o600)
	m = send(t, m, typ("k")...)
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	m = send(t, m, cmd())
	want(t, view(m), "FAILED", "checksum mismatch")
}
