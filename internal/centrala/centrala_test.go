package centrala

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 25, 17, 45, 0, 0, time.Local)

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{
		"Napraw zażółć gęślą jaźń": "napraw-zazolc-gesla-jazn",
		"  ":                       "session",
		"fix the build, then ship it now please!": "fix-the-build-then-ship",
		"Ünïcödé — Straße":                        "unicode-strasse",
	} {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
	if s := Slugify(strings.Repeat("abcdefghij ", 5)); len(s) > 32 {
		t.Errorf("slug too long: %q", s)
	}
}

func newRoot(t *testing.T) Root {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CENTRALA_WS", "")
	return Root(filepath.Join(t.TempDir(), "c"))
}

func TestCreateListFindDone(t *testing.T) {
	r := newRoot(t)
	a, err := r.Create("first", "first mission\nwith detail", "/tmp", t0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := r.Create("first", "", "/x", t0) // same minute+slug → -2
	c, _ := r.Create("other", "second", "/y", t0.Add(time.Minute))
	if b.Name != a.Name+"-2" {
		t.Fatalf("collision name = %q", b.Name)
	}
	if a.Mission != "first mission\nwith detail" || a.Status != StatusActive || a.LaunchedFrom != "/tmp" || !a.Created.Equal(t0) {
		t.Fatalf("loaded %+v", a)
	}
	if b.Mission != "(given in chat)" {
		t.Fatalf("empty mission = %q", b.Mission)
	}
	all, _ := r.List()
	if len(all) != 3 || all[2].Name != c.Name {
		t.Fatalf("list = %v", all)
	}
	if w, _ := r.Find("-"); w.Name != c.Name {
		t.Fatalf("newest = %s", w.Name)
	}
	if w, err := r.Find("other"); err != nil || w.Name != c.Name {
		t.Fatalf("substring: %v %v", w, err)
	}
	if _, err := r.Find("first"); err == nil || !strings.Contains(err.Error(), "matches 2") {
		t.Fatalf("ambiguous: %v", err)
	}
	if _, err := r.Find("nope"); !errors.Is(err, ErrNoWorkspace) {
		t.Fatalf("missing: %v", err)
	}
	// seeded session env
	s, _ := ReadSettings(WorkspaceTarget(a).File)
	if env := s["env"].(map[string]any); env["CENTRALA_WS"] != a.Path {
		t.Fatalf("env = %v", env)
	}
	t.Setenv("CENTRALA_WS", a.Path)
	if w, ok := r.Current(); !ok || w.Name != a.Name {
		t.Fatalf("current = %v %v", w, ok)
	}
	if err := MarkDone(a, "shipped", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	a2, _ := Load(a.Path)
	if a2.Status != StatusDone || a2.Finished.IsZero() {
		t.Fatalf("done = %+v", a2)
	}
	raw, _ := os.ReadFile(filepath.Join(a.Path, "MISSION.md"))
	if !strings.HasSuffix(string(raw), "shipped\n") {
		t.Fatalf("outcome note missing: %q", raw)
	}
}

func TestApplyGuardrailsAndUndo(t *testing.T) {
	r := newRoot(t)
	w, _ := r.Create("x", "m", "/", t0)
	tg := WorkspaceTarget(w)
	dir := t.TempDir()
	refused := []Change{
		{Op: "allow", Args: []string{"Bash(*)"}},
		{Op: "allow", Args: []string{"Bash"}},
		{Op: "allow", Args: []string{"Bash(sudo pacman -S *)"}},
		{Op: "allow", Args: []string{"Bash(env sudo x)"}},
		{Op: "allow", Args: []string{"Bash(bash -c *)"}},
		{Op: "allow", Args: []string{"Bash(python3 *)"}},
		{Op: "add-dir", Args: []string{"/"}},
		{Op: "add-dir", Args: []string{"/etc"}},
		{Op: "env", Args: []string{"ANTHROPIC_BASE_URL=http://x"}},
		{Op: "env", Args: []string{"GH_TOKEN=x"}},
		{Op: "set", Args: []string{"hooks", "{}"}},
		{Op: "set", Args: []string{"apiKeyHelper", "x"}},
		{Op: "set", Args: []string{"sandbox", `{"enabled":false}`}},
		{Op: "set", Args: []string{"enabledPlugins", `{"x@y":true}`}},
		{Op: "set", Args: []string{"cleanupPeriodDays", "0"}},
		{Op: "set", Args: []string{"enableAllProjectMcpServers", "true"}},
		{Op: "env", Args: []string{"BASH_ENV=/tmp/x.sh"}},
		{Op: "env", Args: []string{"PATH=/tmp:/usr/bin"}},
		{Op: "env", Args: []string{"LD_PRELOAD=/tmp/x.so"}},
		{Op: "env", Args: []string{"BASH_FUNC_git%%=() { :; }"}},
		{Op: "env", Args: []string{"CLAUDE_CODE_SHELL=/bin/sh"}},
		{Op: "env", Args: []string{"https_proxy=http://x"}},
		{Op: "allow", Args: []string{"Bash(env *)"}},
		{Op: "allow", Args: []string{"Bash(xargs *)"}},
		{Op: "allow", Args: []string{"Bash(timeout 5 *)"}},
		{Op: "allow", Args: []string{"Bash(find *)"}},
		{Op: "allow", Args: []string{"Bash(* --version)"}},
		{Op: "allow", Args: []string{"Bash(/usr/bin/python3 x.py)"}},
		{Op: "allow", Args: []string{"Bash(sh:*)"}},
		{Op: "allow", Args: []string{"Edit"}},
		{Op: "allow", Args: []string{"Edit(**)"}},
		{Op: "allow", Args: []string{"Write(~/.claude/settings.json)"}},
		{Op: "allow", Args: []string{"Edit(~/.zshrc)"}},
		{Op: "allow", Args: []string{"Read(~/.ssh/id_ed25519)"}},
	}
	for _, c := range refused {
		if _, err := Apply(tg, c, t0); !errors.Is(err, ErrRefused) {
			t.Errorf("%v: want refusal, got %v", c, err)
		}
	}
	if _, err := Apply(r.BaseTarget(), Change{Op: "undeny", Args: []string{"Read(x)"}}, t0); !errors.Is(err, ErrRefused) {
		t.Errorf("base undeny not refused: %v", err)
	}
	if _, err := Apply(tg, Change{Op: "add-dir", Args: []string{"/etc"}, Force: true}, t0); err != nil {
		t.Errorf("forced system dir: %v", err)
	}
	ok := []Change{
		{Op: "add-dir", Args: []string{dir}, Reason: "data"},
		{Op: "allow", Args: []string{"Bash(docker ps *)"}},
		{Op: "env", Args: []string{"FOO=bar"}},
		{Op: "env", Args: []string{"GOFLAGS=-mod=mod"}},
		{Op: "allow", Args: []string{"Bash(docker compose *)"}},
		{Op: "allow", Args: []string{"Bash(git status:*)"}},
		{Op: "allow", Args: []string{"Edit(src/**)"}},
		{Op: "allow", Args: []string{"WebFetch(domain:example.com)"}},
		{Op: "set", Args: []string{"includeCoAuthoredBy", "false"}},
	}
	for i, c := range ok {
		if _, err := Apply(tg, c, t0.Add(time.Duration(i+1)*time.Second)); err != nil {
			t.Fatalf("%v: %v", c, err)
		}
	}
	s, _ := ReadSettings(tg.File)
	perms := s["permissions"].(map[string]any)
	if !slices.Contains(strList(perms["additionalDirectories"]), dir) || !slices.Contains(strList(perms["allow"]), "Bash(docker ps *)") {
		t.Fatalf("perms = %v", perms)
	}
	if s["includeCoAuthoredBy"] != false || s["env"].(map[string]any)["FOO"] != "bar" || s["env"].(map[string]any)["CENTRALA_WS"] != w.Path {
		t.Fatalf("settings = %v", s)
	}
	if _, err := Apply(tg, Change{Op: "allow", Args: []string{"Bash(docker ps *)"}}, t0); err == nil {
		t.Fatal("duplicate accepted")
	}
	if _, err := Undo(tg, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	s, _ = ReadSettings(tg.File)
	if _, has := s["includeCoAuthoredBy"]; has {
		t.Fatalf("undo did not revert the last change: %v", s)
	}
	if _, err := Apply(tg, Change{Op: "unallow", Args: []string{"Bash(docker ps *)"}}, t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	log, _ := os.ReadFile(tg.Log)
	if !strings.Contains(string(log), "perm add-dir "+dir+"  # data") || !strings.Contains(string(log), "undo → restored") {
		t.Fatalf("log = %s", log)
	}
}

func TestInitAndArgs(t *testing.T) {
	r := newRoot(t)
	home, _ := os.UserHomeDir()
	extra := t.TempDir()
	done, err := r.Init(InitOptions{Dirs: []string{extra}, Preload: []string{"~/helpers.sh"}, Memory: "~/mem", Mode: "auto", Shell: "none"})
	if err != nil {
		t.Fatal(err, done)
	}
	s, err := ReadSettings(r.BaseSettings())
	if err != nil {
		t.Fatal(err)
	}
	perms := s["permissions"].(map[string]any)
	if got := strList(perms["additionalDirectories"]); !slices.Equal(got, []string{home, "/tmp", extra}) {
		t.Fatalf("dirs = %v", got)
	}
	if perms["defaultMode"] != "auto" || s["autoMemoryDirectory"] != "~/mem" || s["env"] != nil {
		t.Fatalf("settings = %v", s)
	}
	js, _ := json.Marshal(s["hooks"])
	if !strings.Contains(string(js), filepath.Join(home, "helpers.sh")) {
		t.Fatalf("preload not expanded: %s", js)
	}
	claude, _ := os.ReadFile(filepath.Join(r.Path(), "CLAUDE.md"))
	if strings.Contains(string(claude), "{{") || !strings.Contains(string(claude), extra) {
		t.Fatal("CLAUDE.md template not filled")
	}
	// second run keeps user files
	_ = os.WriteFile(r.BaseSettings(), []byte(`{"mine":true}`), 0o644)
	done, _ = r.Init(InitOptions{})
	if raw, _ := os.ReadFile(r.BaseSettings()); string(raw) != `{"mine":true}` || !strings.HasPrefix(done[0], "kept") {
		t.Fatalf("init overwrote settings: %s %v", raw, done)
	}

	w, _ := r.Create("s", "do it", "/src", t0)
	sh, _ := os.Executable()
	argv, err := r.Args(Config{Claude: sh, Model: "opus"}, Launch{WS: w, Prompt: "do it", Effort: "high", BG: true, Extra: []string{"-p"}})
	if err != nil {
		t.Fatal(err)
	}
	j := strings.Join(argv, " ")
	for _, want := range []string{"--settings " + r.BaseSettings(), "-n hq:s", "--model opus", "--effort high", "--bg", "The user launched it from: /src."} {
		if !strings.Contains(j, want) {
			t.Errorf("argv missing %q: %s", want, j)
		}
	}
	if argv[len(argv)-2] != "-p" || argv[len(argv)-1] != "do it" {
		t.Errorf("prompt must come last: %v", argv[len(argv)-2:])
	}
	env := strings.Join(r.Env(Config{Shell: "/bin/sh"}, w), "\n")
	if !strings.Contains(env, "CENTRALA_WS="+w.Path) || !strings.Contains(env, "CLAUDE_CODE_SHELL=/bin/sh") {
		t.Errorf("env = %s", env)
	}
}

func TestTrust(t *testing.T) {
	r := newRoot(t)
	cj := ClaudeJSON()
	_ = os.WriteFile(cj, []byte(`{"numStartups": 12345678901234567, "projects": {"/other": {"x": 1}}}`), 0o600)
	if r.Trusted() {
		t.Fatal("trusted before")
	}
	if changed, err := r.Trust(); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if !r.Trusted() {
		t.Fatal("not trusted after")
	}
	raw, _ := os.ReadFile(cj)
	if !strings.Contains(string(raw), "12345678901234567") || !strings.Contains(string(raw), `"/other"`) {
		t.Fatalf("other state lost: %s", raw)
	}
	if st, _ := os.Stat(cj); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode changed: %v", st.Mode())
	}
	if changed, _ := r.Trust(); changed {
		t.Fatal("second trust changed the file")
	}
}
