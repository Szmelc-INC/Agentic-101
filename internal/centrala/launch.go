package centrala

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Config is the optional <root>/config.json.
type Config struct {
	Claude     string   `json:"claude,omitempty"`      // claude binary (default: from PATH)
	Shell      string   `json:"shell,omitempty"`       // CLAUDE_CODE_SHELL (default /usr/bin/bash or /bin/bash; "" + NoShell = keep)
	NoShell    bool     `json:"no_shell,omitempty"`    // don't override the Bash tool shell
	NamePrefix string   `json:"name_prefix,omitempty"` // session display-name prefix (default "hq:")
	Model      string   `json:"model,omitempty"`       // default --model
	Effort     string   `json:"effort,omitempty"`      // default --effort
	ExtraArgs  []string `json:"extra_args,omitempty"`  // always passed to claude
}

// LoadConfig reads config.json (zero Config when missing).
func (r Root) LoadConfig() (Config, error) {
	var c Config
	raw, err := os.ReadFile(r.ConfigFile())
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, fmt.Errorf("%s: %v", r.ConfigFile(), err)
	}
	return c, nil
}

// ShellPath is the shell forced on the Bash tool ("" = none).
func (c Config) ShellPath() string {
	if c.NoShell {
		return ""
	}
	if c.Shell != "" {
		return c.Shell
	}
	for _, p := range []string{"/usr/bin/bash", "/bin/bash"} {
		if st, err := os.Stat(p); err == nil && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// ClaudeBin resolves the claude executable.
func (c Config) ClaudeBin() (string, error) {
	name := c.Claude
	if name == "" {
		name = "claude"
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("claude binary not found (%s); set \"claude\" in config.json", name)
	}
	return p, nil
}

// Launch describes one claude invocation in a workspace.
type Launch struct {
	WS       Workspace
	Prompt   string   // initial prompt ("" = none)
	Model    string   // --model
	Effort   string   // --effort
	BG       bool     // --bg
	Continue bool     // --continue (resume)
	Extra    []string // passed through verbatim (after defaults)
}

// Args builds argv (argv[0] = claude path) for l.
func (r Root) Args(c Config, l Launch) ([]string, error) {
	bin, err := c.ClaudeBin()
	if err != nil {
		return nil, err
	}
	prefix := c.NamePrefix
	if prefix == "" {
		prefix = "hq:"
	}
	args := []string{bin, "--settings", r.BaseSettings(), "-n", prefix + l.WS.Slug(),
		"--append-system-prompt", fmt.Sprintf("Centrala workspace: %s (read its MISSION.md; rules in %s/CLAUDE.md). The user launched it from: %s.",
			l.WS.Path, r.Path(), orQ(l.WS.LaunchedFrom))}
	model, effort := firstNonEmpty(l.Model, c.Model), firstNonEmpty(l.Effort, c.Effort)
	if model != "" {
		args = append(args, "--model", model)
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	if l.BG {
		args = append(args, "--bg")
	}
	if l.Continue {
		args = append(args, "--continue")
	}
	args = append(args, c.ExtraArgs...)
	args = append(args, l.Extra...)
	if strings.TrimSpace(l.Prompt) != "" {
		args = append(args, l.Prompt)
	}
	return args, nil
}

// Env is the environment for a claude launched in w.
func (r Root) Env(c Config, w Workspace) []string {
	env := os.Environ()
	set := func(k, v string) {
		for i, kv := range env {
			if strings.HasPrefix(kv, k+"=") {
				env[i] = k + "=" + v
				return
			}
		}
		env = append(env, k+"="+v)
	}
	set("CENTRALA_WS", w.Path)
	set("CENTRALA_ROOT", r.Path())
	if sh := c.ShellPath(); sh != "" {
		set("CLAUDE_CODE_SHELL", sh)
	}
	return env
}

func orQ(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
