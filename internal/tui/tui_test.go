package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/Szmelc-INC/Agentic-101/internal/config"
)

func line(id, text, tool string) string {
	l := `{"type":"assistant","timestamp":"2026-12-09T01:15:36Z","message":{"id":"` + id + `","stop_reason":"tool_use","content":[{"type":"text","text":"` + text + `"}`
	if tool != "" {
		l += `,{"type":"tool_use","name":"` + tool + `"}`
	}
	return l + "]}}\n"
}

func key(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

func TestHoldKeepsViewWhileNewEntriesArrive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	_ = os.WriteFile(path, []byte(line("m1", "one", "Read")+line("m2", "two", "Edit")), 0o644)

	cfg := config.Default()
	cfg.Markdown = false
	m := New(cfg, Source{Session: path}, true)
	m.pane = "" // never touch tmux in tests
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 4})
	m.Update(tickMsg(time.Now()))

	view := ansi.Strip(m.View())
	if !strings.Contains(view, "LIVE") || !strings.Contains(view, "2/2") || !strings.Contains(view, "two") {
		t.Fatalf("live view:\n%s", view)
	}

	m.Update(key("k"))
	view = ansi.Strip(m.View())
	if !strings.Contains(view, "HOLD") || !strings.Contains(view, "1/2") || !strings.Contains(view, "+1 newer") || !strings.Contains(view, "one") {
		t.Fatalf("hold view:\n%s", view)
	}

	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(line("m3", "three", "Bash"))
	f.Close()
	m.Update(tickMsg(time.Now()))
	view = ansi.Strip(m.View())
	if !strings.Contains(view, "1/3") || !strings.Contains(view, "+2 newer") || !strings.Contains(view, "one") {
		t.Fatalf("hold must not move:\n%s", view)
	}

	m.Update(key("g"))
	view = ansi.Strip(m.View())
	if !strings.Contains(view, "LIVE") || !strings.Contains(view, "3/3") || !strings.Contains(view, "three") {
		t.Fatalf("back to live:\n%s", view)
	}

	m.Update(key("0"))
	m.Update(key("j"))
	m.Update(key("j"))
	if m.cursor != live {
		t.Errorf("stepping onto the newest must re-arm LIVE, cursor=%d", m.cursor)
	}
}

func TestPaletteGotoAndExport(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	_ = os.WriteFile(path, []byte(line("m1", "one", "")+line("m2", "two", "")+line("m3", "three", "")), 0o644)
	cfg := config.Default()
	cfg.Markdown = false
	m := New(cfg, Source{Session: path}, true)
	m.pane = ""
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 4})
	m.Update(tickMsg(time.Now()))

	m.exec("goto 1")
	if m.index() != 0 {
		t.Errorf("goto 1 → index %d", m.index())
	}
	out := filepath.Join(dir, "x.md")
	m.exec("export " + out)
	data, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(data), "## #3") {
		t.Errorf("export: %v\n%s", err, data)
	}
}

func TestOverlayRestoresCollapsedHeight(t *testing.T) {
	var calls []int
	resize = func(_ string, rows int) { calls = append(calls, rows) }
	defer func() { resize = func(pane string, rows int) {} }()

	m := New(config.Default(), Source{Session: "/nonexistent.jsonl"}, true)
	m.pane = "%9"
	m.collapsed = true
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 1})
	m.growFor(20)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m.restore()
	if len(calls) < 2 || calls[len(calls)-1] != 1 {
		t.Fatalf("resize calls %v: the last must restore the collapsed height 1", calls)
	}
}
