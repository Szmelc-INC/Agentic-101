package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Szmelc-INC/Agentic-101/internal/centrala"
)

func TestAutopilotHookExitCode(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("AGENTIC_AUTOPILOT_CONFIG", filepath.Join(dir, "none.json"))
	t.Setenv("PATH", os.Getenv("PATH")) // the command replaces it
	t.Setenv("SZ_AUTOPILOT", "T-0001")
	st := filepath.Join(dir, "agentic", "autopilot")
	if err := os.MkdirAll(st, 0o755); err != nil {
		t.Fatal(err)
	}
	hook := func(cmd string) (int, string) {
		var out, errw bytes.Buffer
		root := NewRoot(&out, &errw)
		root.SetIn(strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"` + cmd + `"}}`))
		root.SetArgs([]string{"autopilot", "hook", "pre"})
		return ExitCode(root.Execute(), &errw), errw.String()
	}
	if code, msg := hook("make"); code != 0 {
		t.Fatalf("no hold: %d %s", code, msg)
	}
	if err := os.WriteFile(filepath.Join(st, "hold"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if code, msg := hook("make"); code != 2 || !strings.HasPrefix(msg, "BUDGET HOLD") {
		t.Fatalf("hold: %d %q", code, msg) // Claude Code blocks a call only on 2
	}
	if code, _ := hook("git push"); code != 0 {
		t.Fatalf("checkpoint refused: %d", code)
	}
	t.Setenv("SZ_AUTOPILOT", "")
	if code, _ := hook("make"); code != 0 {
		t.Fatalf("refused outside a worker: %d", code)
	}
}

func TestExitCode(t *testing.T) {
	var b bytes.Buffer
	if c := ExitCode(errors.New("x"), &b); c != 1 || b.String() != "agentic: x\n" {
		t.Fatalf("%d %q", c, b.String())
	}
}

func TestAutopilotCommands(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AP_MODE", "")
	t.Setenv("AP_MAX", "")
	t.Setenv("PATH", os.Getenv("PATH"))
	for _, c := range []struct{ args, want string }{
		{"mode eco", "mode: ECO"}, {"max 3", "worker cap: 3"}, {"max", "worker cap: 3"},
		{"until 2027-01-03", "2027-01-03 00:00"}, {"until clear", "none"},
		{"trickle off", "trickle: off"}, {"trickle on", "trickle: on"},
		{"score T-0001 5 4 2 1 why", "T-0001 scored"}, {"escalate T-0001 high", "next run at effort high"},
		{"prompt ranker", "{{.Self}} rank show"}, {"config --init", "wrote "}, {"config", `"max_workers": 2`},
	} {
		if out := run(t, append([]string{"autopilot"}, strings.Fields(c.args)...)...); !strings.Contains(out, c.want) {
			t.Errorf("%s: %q, want %q", c.args, out, c.want)
		}
	}
}

func TestMountedCommands(t *testing.T) {
	var b bytes.Buffer
	if c := ExitCode(centrala.ErrRefused, &b); c != 3 {
		t.Fatalf("refused: exit %d, the centrala binary uses 3", c)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CENTRALA_ROOT", t.TempDir())
	if out := run(t, "centrala", "ls", "--json"); strings.TrimSpace(out) == "" {
		t.Fatal("centrala ls printed nothing")
	}
	root := NewRoot(&b, &b)
	for _, p := range [][]string{{"budget", "plan"}, {"centrala", "perm"}, {"hq", "resume"}, {"ap", "tick"}} {
		if c, _, err := root.Find(p); err != nil || c.Name() != p[1] {
			t.Errorf("%v: %v %v", p, c.CommandPath(), err)
		}
	}
	if c, _, _ := root.Find([]string{"budget", "completion"}); c.Name() == "completion" {
		t.Error("mounted commands must not have their own completion")
	}
}
