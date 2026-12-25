package centrala

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed templates/CLAUDE.md
var claudeTemplate string

// InitOptions shape the generated base settings.
type InitOptions struct {
	Dirs    []string // extra working dirs (home and /tmp are always added)
	Memory  string   // autoMemoryDirectory ("" = per-project default)
	Preload []string // files sourced before every Bash call (SessionStart → CLAUDE_ENV_FILE)
	Mode    string   // permissions.defaultMode ("" = leave to user settings)
	Shell   string   // CLAUDE_CODE_SHELL ("" = auto: bash if present; "none" = don't set)
	Trust   bool     // mark the root trusted in ~/.claude.json
	Force   bool     // overwrite existing settings.json / CLAUDE.md
}

// DefaultDeny keeps key material out of reach whatever the session adds.
var DefaultDeny = []string{"Read(~/.ssh/id_*)", "Edit(~/.ssh/**)", "Read(~/.gnupg/private-keys-v1.d/**)", "Read(~/.claude/.credentials.json)"}

// BaseSettings renders the base settings for o.
func BaseSettings(o InitOptions) (map[string]any, []string) {
	home, _ := os.UserHomeDir()
	dirs := []string{home, "/tmp"}
	for _, d := range o.Dirs {
		if abs, err := filepath.Abs(d); err == nil && !containsStr(dirs, abs) {
			dirs = append(dirs, abs)
		}
	}
	perms := map[string]any{
		"additionalDirectories": toAny(dirs),
		"allow":                 toAny([]string{"Bash(centrala *)", "Bash(hq *)"}),
		"deny":                  toAny(DefaultDeny),
	}
	if o.Mode != "" {
		perms["defaultMode"] = o.Mode
	}
	s := map[string]any{"permissions": perms, "worktree": map[string]any{"bgIsolation": "none"}}
	if o.Memory != "" {
		s["autoMemoryDirectory"] = o.Memory
	}
	shell := o.Shell
	if shell == "" {
		shell = Config{}.ShellPath()
	}
	if shell != "" && shell != "none" {
		s["env"] = map[string]any{"CLAUDE_CODE_SHELL": shell}
	}
	if len(o.Preload) > 0 {
		var lines []string
		for _, p := range o.Preload {
			if strings.HasPrefix(p, "~/") {
				p = filepath.Join(home, p[2:])
			}
			q := shellQuote(p)
			lines = append(lines, fmt.Sprintf("[ -r %s ] && . %s >/dev/null 2>&1", q, q))
		}
		cmd := fmt.Sprintf("[ -n \"$CLAUDE_ENV_FILE\" ] && printf '%%s\\n' %s >> \"$CLAUDE_ENV_FILE\"; true", shellQuote(strings.Join(lines, "; ")))
		s["hooks"] = map[string]any{"SessionStart": []any{map[string]any{"hooks": []any{
			map[string]any{"type": "command", "command": cmd, "timeout": 5},
		}}}}
	}
	return s, dirs
}

// Init creates or completes the root. It never overwrites user files
// unless o.Force, and returns one line per action taken.
func (r Root) Init(o InitOptions) ([]string, error) {
	var done []string
	if err := os.MkdirAll(r.WSDir(), 0o755); err != nil {
		return nil, err
	}
	settings, dirs := BaseSettings(o)
	writeIf := func(path, content string, force bool) error {
		if _, err := os.Stat(path); err == nil && !force {
			done = append(done, "kept "+path)
			return nil
		}
		if err := WriteAtomic(path, []byte(content)); err != nil {
			return err
		}
		done = append(done, "wrote "+path)
		return nil
	}
	js, _ := json.MarshalIndent(settings, "", "  ")
	claude := strings.NewReplacer("{{ROOT}}", r.Path(), "{{DIRS}}", "`"+strings.Join(dirs, "`, `")+"`").Replace(claudeTemplate)
	steps := []struct {
		path, content string
		force         bool
	}{
		{r.BaseSettings(), string(js) + "\n", o.Force},
		{filepath.Join(r.Path(), "CLAUDE.md"), claude, o.Force},
		{filepath.Join(r.Path(), "GOALS.md"), "# Centrala — goals\n\n## Close-ended\n- \n\n## Open-ended\n- \n", false},
		{filepath.Join(r.Path(), ".gitignore"), "ws/\n.settings-history/\nCHANGES.log\nconfig.json\n", false},
	}
	for _, s := range steps {
		if err := writeIf(s.path, s.content, s.force); err != nil {
			return done, err
		}
	}
	if !isGitRepo(r.Path()) {
		if git, err := exec.LookPath("git"); err == nil {
			if out, err := exec.Command(git, "-C", r.Path(), "init", "-q").CombinedOutput(); err != nil {
				return done, fmt.Errorf("git init: %v: %s", err, out)
			}
			done = append(done, "git init "+r.Path()+" (trust is keyed on the repo root, so one trust covers every workspace)")
		}
	}
	if o.Trust {
		changed, err := r.Trust()
		if err != nil {
			return done, err
		}
		if changed {
			done = append(done, "trusted "+r.Path()+" in "+ClaudeJSON())
		} else {
			done = append(done, "already trusted: "+r.Path())
		}
	}
	return done, nil
}

// ClaudeJSON is Claude Code's global state file.
func ClaudeJSON() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, ".claude.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude.json")
}

func readClaudeJSON() (map[string]any, error) {
	raw, err := os.ReadFile(ClaudeJSON())
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber() // keep numbers exactly as they were
	m := map[string]any{}
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("%s: %v", ClaudeJSON(), err)
	}
	return m, nil
}

// Trusted reports whether the root has hasTrustDialogAccepted.
func (r Root) Trusted() bool {
	m, err := readClaudeJSON()
	if err != nil {
		return false
	}
	projects, _ := m["projects"].(map[string]any)
	p, _ := projects[r.Path()].(map[string]any)
	v, _ := p["hasTrustDialogAccepted"].(bool)
	return v
}

// Trust sets hasTrustDialogAccepted for the root (one atomic rewrite of
// ~/.claude.json; running sessions may rewrite the file concurrently, so
// run it once at setup). Reports whether anything changed.
func (r Root) Trust() (bool, error) {
	if r.Trusted() {
		return false, nil
	}
	m, err := readClaudeJSON()
	if errors.Is(err, os.ErrNotExist) {
		m, err = map[string]any{}, nil
	}
	if err != nil {
		return false, err
	}
	projects, _ := m["projects"].(map[string]any)
	if projects == nil {
		projects = map[string]any{}
	}
	p, _ := projects[r.Path()].(map[string]any)
	if p == nil {
		p = map[string]any{}
	}
	p["hasTrustDialogAccepted"] = true
	projects[r.Path()] = p
	m["projects"] = projects
	js, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return false, err
	}
	return true, WriteAtomic(ClaudeJSON(), append(js, '\n'))
}

// Check is one doctor finding.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// Doctor inspects the setup.
func (r Root) Doctor(c Config) []Check {
	var out []Check
	add := func(name string, ok bool, detail string) { out = append(out, Check{name, ok, detail}) }
	if bin, err := c.ClaudeBin(); err != nil {
		add("claude", false, err.Error())
	} else {
		add("claude", true, bin)
	}
	if _, err := os.Stat(r.WSDir()); err != nil {
		add("root", false, r.Path()+" not initialized: run `centrala init --trust`")
		return out
	}
	add("root", true, r.Path())
	if _, err := ReadSettings(r.BaseSettings()); err != nil {
		add("base settings", false, err.Error())
	} else if _, err := os.Stat(r.BaseSettings()); err != nil {
		add("base settings", false, "missing: run `centrala init`")
	} else {
		add("base settings", true, r.BaseSettings())
	}
	add("git root", isGitRepo(r.Path()), "a git repo at the root lets one trust cover all workspaces")
	add("trusted", r.Trusted(), "hasTrustDialogAccepted in "+ClaudeJSON()+" (`centrala init --trust`, or accept the dialog once)")
	if sh := c.ShellPath(); sh != "" {
		add("bash tool shell", true, sh+" (non-interactive: no interactive aliases)")
	} else {
		add("bash tool shell", true, "not overridden")
	}
	if _, err := exec.LookPath("hq"); err != nil {
		add("hq alias", true, "not on PATH — fine with `eval \"$(centrala shell-init zsh)\"`, else symlink hq → centrala")
	} else {
		add("hq alias", true, "hq on PATH")
	}
	return out
}

func isGitRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func containsStr(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
