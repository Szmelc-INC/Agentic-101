package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Szmelc-INC/Agentic-101/internal/centrala"
)

func run(t *testing.T, root string, exec *[]string, args ...string) (string, error) {
	t.Helper()
	var out, errw bytes.Buffer
	// record instead of replacing the process
	execHook = func(_ string, argv, _ []string, dir string) error {
		*exec = append([]string{dir}, argv...)
		return nil
	}
	defer func() { execHook = nil }()
	cmd := NewRoot(&out, &errw)
	cmd.SetArgs(append([]string{"--root", root, "--no-color"}, args...))
	err := cmd.Execute()
	return out.String() + errw.String(), err
}

func TestNewResumePermDone(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CENTRALA_WS", "")
	root := filepath.Join(t.TempDir(), "c")
	self, _ := os.Executable()
	r := centrala.Root(root)
	if _, err := r.Init(centrala.InitOptions{Shell: "none"}); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(r.ConfigFile(), []byte(`{"claude": "`+self+`"}`), 0o644)

	var got []string
	if _, err := run(t, root, &got, "-m", "haiku", "fix", "the", "thing", "--", "-p"); err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || !strings.Contains(got[0], "-fix-the-thing") {
		t.Fatalf("exec = %v", got)
	}
	j := strings.Join(got, " ")
	if !strings.Contains(j, "--model haiku") || !strings.HasSuffix(j, "-p fix the thing") {
		t.Fatalf("argv = %s", j)
	}
	ws := got[0]

	got = nil
	if _, err := run(t, root, &got, "resume", "fix"); err != nil || !strings.Contains(strings.Join(got, " "), "--continue") || got[0] != ws {
		t.Fatalf("resume: %v %v", got, err)
	}
	out, err := run(t, root, &got, "ls")
	if err != nil || !strings.Contains(out, "fix the thing") {
		t.Fatalf("ls: %q %v", out, err)
	}
	t.Setenv("CENTRALA_WS", ws)
	if out, err := run(t, root, &got, "perm", "allow", "Bash(*)"); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("refusal: %q %v", out, err)
	}
	if _, err := run(t, root, &got, "perm", "add-dir", t.TempDir(), "-r", "test"); err != nil {
		t.Fatal(err)
	}
	out, _ = run(t, root, &got, "hook", "session-start")
	if !strings.Contains(out, "Mission: fix the thing") || !strings.Contains(out, "additionalDirectories=") {
		t.Fatalf("hook: %q", out)
	}
	if _, err := run(t, root, &got, "done", "ok"); err != nil {
		t.Fatal(err)
	}
	w, _ := centrala.Load(ws)
	if w.Status != centrala.StatusDone {
		t.Fatalf("status = %s", w.Status)
	}
	for _, sh := range []string{"zsh", "bash", "fish"} {
		out, err := run(t, root, &got, "shell-init", sh)
		if err != nil || !strings.Contains(out, "hq") || !strings.Contains(out, "hqcd") {
			t.Fatalf("shell-init %s: %v %q", sh, err, out)
		}
	}
}
