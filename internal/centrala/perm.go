package centrala

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// Target is the settings file a perm change writes, plus its change log.
// Workspace targets are hot-reloaded by Claude Code; the base file applies
// to sessions started afterwards.
type Target struct {
	File string `json:"file"`
	Log  string `json:"log"`
	Base bool   `json:"base"`
}

// WorkspaceTarget is <ws>/.claude/settings.local.json.
func WorkspaceTarget(w Workspace) Target {
	return Target{File: filepath.Join(w.Path, ".claude", "settings.local.json"), Log: filepath.Join(w.Path, "logs", "settings.md")}
}

// BaseTarget is the shared base settings file.
func (r Root) BaseTarget() Target {
	return Target{File: r.BaseSettings(), Log: r.ChangeLog(), Base: true}
}

// Change is one perm operation.
type Change struct {
	Op     string   // add-dir rm-dir allow ask deny unallow unask undeny env unenv set unset
	Args   []string // operands
	Reason string   // recorded in the log
	Force  bool     // allow system roots for add-dir
}

// Ops lists every Change.Op with its usage (for help and completion).
var Ops = [][2]string{
	{"add-dir", "PATH      add a working directory (cd into it sticks)"},
	{"rm-dir", "PATH       remove a working directory"},
	{"allow", "RULE        add an allow rule, e.g. 'Bash(docker compose *)'"},
	{"ask", "RULE          add an ask rule"},
	{"deny", "RULE         add a deny rule"},
	{"unallow", "RULE      remove an allow rule"},
	{"unask", "RULE        remove an ask rule"},
	{"undeny", "RULE       remove a deny rule this scope added"},
	{"env", "KEY=VALUE     set a session env var (later Bash calls)"},
	{"unenv", "KEY         remove a session env var"},
	{"set", "KEY JSON      set any other top-level settings key"},
	{"unset", "KEY         remove a top-level settings key"},
}

var (
	blanket   = map[string]bool{"*": true, "Bash": true, "Bash(*)": true, "Bash(:*)": true, "Bash(**)": true}
	privRule  = regexp.MustCompile(`^Bash\((env |exec |nohup |command )?(sudo|pkexec|su|doas|bash|sh|zsh|dash|fish|python3?|perl|ruby|node|deno|bun|eval)\b`)
	envDenied = regexp.MustCompile(`^(ANTHROPIC_|CLAUDE_CODE_OAUTH|CLAUDE_CONFIG_DIR$|AWS_|GOOGLE_|AZURE_|.*(TOKEN|SECRET|PASSWORD|API_KEY|APIKEY)$)`)
	setDenied = map[string]bool{"hooks": true, "apiKeyHelper": true, "awsAuthRefresh": true, "awsCredentialExport": true, "statusLine": true, "forceLoginMethod": true, "forceLoginOrgUUID": true, "permissions": true, "env": true, "disableAllHooks": true,
		"sandbox": true, "skipDangerousModePermissionPrompt": true, "disableBypassPermissionsMode": true, "allowManagedHooksOnly": true}
	systemDirs = []string{"/etc", "/usr", "/boot", "/root", "/proc", "/sys", "/dev", "/var", "/bin", "/sbin", "/lib", "/lib64", "/opt", "/srv"}
)

// ErrRefused marks a change the guardrails reject; the agent should ask a human.
var ErrRefused = errors.New("refused")

func refuse(format string, a ...any) error {
	return fmt.Errorf("%w: %s — ask the user", ErrRefused, fmt.Sprintf(format, a...))
}

// ReadSettings parses a settings file ({} when missing).
func ReadSettings(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || (err == nil && strings.TrimSpace(string(raw)) == "") {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string]any{}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON (%v); fix it or `centrala perm undo`", path, err)
	}
	return m, nil
}

func strList(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// NormDir validates and absolutizes a working-directory candidate.
func NormDir(p string, force bool) (string, error) {
	if strings.HasPrefix(p, "~/") || p == "~" {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if abs == "/" {
		return "", refuse("'/' as a working directory")
	}
	for _, s := range systemDirs {
		if (abs == s || strings.HasPrefix(abs, s+"/")) && !force {
			return "", refuse("%s is under a system root (re-run with --force only if the job really needs it)", abs)
		}
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%s is not a directory", abs)
	}
	return abs, nil
}

// Apply validates c, edits t.File atomically (backing up the old version)
// and appends one line to t.Log. It returns that log line.
func Apply(t Target, c Change, now time.Time) (string, error) {
	data, err := ReadSettings(t.File)
	if err != nil {
		return "", err
	}
	perms, _ := data["permissions"].(map[string]any)
	if perms == nil {
		perms = map[string]any{}
	}
	need := 1
	if c.Op == "set" {
		need = 2
	}
	if len(c.Args) < need {
		return "", fmt.Errorf("perm %s: missing argument", c.Op)
	}
	arg := strings.TrimSpace(c.Args[0])
	editList := func(key, val string, add bool) error {
		l := strList(perms[key])
		has := slices.Contains(l, val)
		switch {
		case add && has:
			return fmt.Errorf("already present: %s", val)
		case add:
			l = append(l, val)
		case !has:
			return fmt.Errorf("not in %s: %s", filepath.Base(t.File), val)
		default:
			l = slices.DeleteFunc(l, func(s string) bool { return s == val })
		}
		if len(l) == 0 {
			delete(perms, key)
		} else {
			perms[key] = toAny(l)
		}
		return nil
	}

	switch c.Op {
	case "add-dir":
		d, err := NormDir(arg, c.Force)
		if err != nil {
			return "", err
		}
		err = editList("additionalDirectories", d, true)
		if err != nil {
			return "", err
		}
	case "rm-dir":
		d, _ := filepath.Abs(arg)
		if err := editList("additionalDirectories", d, false); err != nil {
			return "", err
		}
	case "allow", "ask", "deny":
		if c.Op == "allow" && (blanket[arg] || privRule.MatchString(arg)) {
			return "", refuse("blanket or privileged allow rule %q", arg)
		}
		if err := editList(c.Op, arg, true); err != nil {
			return "", err
		}
	case "unallow", "unask", "undeny":
		if c.Op == "undeny" && t.Base {
			return "", refuse("removing a base deny rule")
		}
		if err := editList(strings.TrimPrefix(c.Op, "un"), arg, false); err != nil {
			return "", err
		}
	case "env", "unenv":
		env, _ := data["env"].(map[string]any)
		if env == nil {
			env = map[string]any{}
		}
		if c.Op == "env" {
			k, v, ok := strings.Cut(arg, "=")
			if !ok || k == "" {
				return "", fmt.Errorf("usage: perm env KEY=VALUE")
			}
			if envDenied.MatchString(k) {
				return "", refuse("env key %s (auth, routing or secret)", k)
			}
			env[k] = v
		} else {
			delete(env, arg)
		}
		if len(env) == 0 {
			delete(data, "env")
		} else {
			data["env"] = env
		}
	case "set", "unset":
		if setDenied[arg] || strings.HasSuffix(arg, "Helper") {
			return "", refuse("setting %q here (use the dedicated subcommand)", arg)
		}
		if c.Op == "set" {
			var v any
			if err := json.Unmarshal([]byte(c.Args[1]), &v); err != nil {
				v = c.Args[1] // plain string
			}
			data[arg] = v
		} else {
			delete(data, arg)
		}
	default:
		return "", fmt.Errorf("unknown perm op %q", c.Op)
	}
	if len(perms) == 0 {
		delete(data, "permissions")
	} else {
		data["permissions"] = perms
	}

	if err := backup(t.File, now); err != nil {
		return "", err
	}
	js, _ := json.MarshalIndent(data, "", "  ")
	if err := WriteAtomic(t.File, append(js, '\n')); err != nil {
		return "", err
	}
	line := "perm " + c.Op + " " + strings.Join(c.Args, " ")
	if c.Reason != "" {
		line += "  # " + c.Reason
	}
	return line, appendLog(t.Log, now, line)
}

func historyDir(file string) string { return filepath.Join(filepath.Dir(file), ".settings-history") }

func backup(file string, now time.Time) error {
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	h := historyDir(file)
	if err := os.MkdirAll(h, 0o755); err != nil {
		return err
	}
	name := filepath.Join(h, filepath.Base(file)+"."+now.Format("20060102-150405.000000000"))
	return os.WriteFile(name, raw, 0o644)
}

func appendLog(path string, now time.Time, line string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "%s %s\n", now.Format("2006-01-02 15:04:05"), line)
	return err
}

// History lists backups of t.File, oldest first.
func History(t Target) []string {
	m, _ := filepath.Glob(filepath.Join(historyDir(t.File), filepath.Base(t.File)+".*"))
	sort.Strings(m)
	return m
}

// Undo restores the newest backup of t.File and returns its name.
func Undo(t Target, now time.Time) (string, error) {
	h := History(t)
	if len(h) == 0 {
		return "", errors.New("nothing to undo")
	}
	last := h[len(h)-1]
	if err := os.Rename(last, t.File); err != nil {
		return "", err
	}
	name := filepath.Base(last)
	return name, appendLog(t.Log, now, "undo → restored "+name)
}
