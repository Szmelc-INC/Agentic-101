package autopilot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
)

// run executes a command; a failure carries the last line of its stderr.
func run(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	if env != nil {
		c.Env = append(os.Environ(), env...)
	}
	var errb bytes.Buffer
	c.Stderr = &errb
	out, err := c.Output()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(errb.String()), "\n")
		return out, fmt.Errorf("%s: %w: %s", name, err, lines[len(lines)-1])
	}
	return out, nil
}

// SzTasks is the TaskSource over a `sz`-compatible CLI:
//
//	sz ls --all --json            → JSON array of Task
//	sz set ID key=value… -m MSG
//	sz show ID                    → text with "- YYYY-MM-DD HH:MM who: …" log lines
type SzTasks struct {
	Cmd string
	By  string // $SZ_BY, the author of every change
}

// List implements TaskSource.
func (t SzTasks) List(ctx context.Context) ([]Task, error) {
	b, err := run(ctx, nil, t.Cmd, "ls", "--all", "--json")
	if err != nil {
		return nil, err
	}
	var out []Task
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("%s ls --json: %w", t.Cmd, err)
	}
	return out, nil
}

// Set implements TaskSource.
func (t SzTasks) Set(ctx context.Context, id string, fields []string, msg string) error {
	_, err := run(ctx, []string{"SZ_BY=" + t.By}, t.Cmd, append(append([]string{"set", id}, fields...), "-m", msg)...)
	return err
}

// LastLog implements TaskSource.
func (t SzTasks) LastLog(ctx context.Context, id string) string {
	b, err := run(ctx, nil, t.Cmd, "show", id)
	if err != nil {
		return ""
	}
	last := ""
	for _, l := range strings.Split(string(b), "\n") {
		if len(l) > 19 && l[:2] == "- " && l[6] == '-' && l[9] == '-' {
			last = strings.TrimPrefix(l[19:], t.By+": ")
		}
	}
	return last
}

// CLIBudget is the Budget over `claude-budget plan --json`.
type CLIBudget struct {
	Cmd string
	Env func() []string // BP_* constants
}

// Plan implements Budget.
func (b CLIBudget) Plan(ctx context.Context, fresh bool) (plan.Result, error) {
	args := []string{"plan", "--json", "--no-color"}
	if fresh {
		args = append(args, "--fresh")
	}
	var r plan.Result
	out, err := run(ctx, b.Env(), b.Cmd, args...)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return r, fmt.Errorf("%s plan --json: %w", b.Cmd, err)
	}
	if r.Tier == "" { // {} or an older format: 0% used would look like a free pass
		return r, fmt.Errorf("%s plan --json: no tier in the answer", b.Cmd)
	}
	return r, nil
}

// Systemd is the Units implementation over systemd --user transient services.
type Systemd struct {
	Cfg Config
	Now func() time.Time
}

func systemctl(ctx context.Context, args ...string) ([]byte, error) {
	return run(ctx, nil, "systemctl", append([]string{"--user"}, args...)...)
}

// Running implements Units.
func (s Systemd) Running(ctx context.Context) []string {
	b, _ := systemctl(ctx, "list-units", "--type=service", "--state=active", "--no-legend", "ap-*.service")
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 0 {
			out = append(out, f[0])
		}
	}
	return out
}

// Active implements Units.
func (s Systemd) Active(ctx context.Context, unit string) bool {
	_, err := systemctl(ctx, "is-active", "--quiet", unit)
	return err == nil
}

// Stop implements Units.
func (s Systemd) Stop(ctx context.Context, units ...string) error {
	_, err := systemctl(ctx, append([]string{"stop", "--no-block"}, units...)...)
	return err
}

// Kick implements Units.
func (s Systemd) Kick(ctx context.Context) error {
	_, err := systemctl(ctx, "start", "--no-block", s.Cfg.Service)
	return err
}

// Disable implements Units.
func (s Systemd) Disable(ctx context.Context) error {
	_, err := systemctl(ctx, "disable", "--now", s.Cfg.Timer)
	return err
}

// Spawn implements Units.
func (s Systemd) Spawn(ctx context.Context, j Job) error {
	argv, err := s.spawnArgs(j)
	if err != nil {
		return err
	}
	_, err = run(ctx, nil, argv[0], argv[1:]...)
	return err
}

func (s Systemd) spawnArgs(j Job) ([]string, error) {
	// systemd wants an absolute path in ExecStopPost.
	self, rest, _ := strings.Cut(s.Cfg.Self, " ")
	bin, err := exec.LookPath(self)
	if err != nil {
		return nil, fmt.Errorf("self command: %w", err)
	}
	ended := strings.Join(strings.Fields(bin+" "+rest+" ended "+j.ID), " ")
	a := []string{"systemd-run", "--user", "--quiet", "--collect", "--unit=" + j.Unit,
		"-p", "RuntimeMaxSec=" + s.Cfg.Limits.RuntimeMax, "-p", "Nice=" + strconv.Itoa(s.Cfg.Limits.Nice),
		"-p", "ExecStopPost=" + ended,
		"-E", "SZ_AUTOPILOT=" + j.ID, "-E", "SZ_BY=" + s.Cfg.Assignee}
	for _, kv := range s.Cfg.BudgetEnv(s.Now()) {
		a = append(a, "-E", kv)
	}
	h := home()
	a = append(a, "-E", "PATH="+s.Cfg.Path, "-E", "HOME="+h, "--working-directory="+h)
	// systemd expands $VAR in the command line; a task title must stay literal.
	prompt := strings.ReplaceAll(j.Prompt, "$", "$$")
	return append(a, s.Cfg.Commands.Launcher, "-s", j.Slug, "-m", j.Model, "-e", j.Effort, prompt,
		"--", "-p", "--output-format", "text"), nil
}

// CmdNotifier is the Notifier over a dc-notify-compatible command:
// CMD -s LEVEL TITLE -F "key|value"…
type CmdNotifier struct{ Cmd string }

// Notify implements Notifier; failures are ignored on purpose (a chat outage
// must not stop the scheduler).
func (n CmdNotifier) Notify(ctx context.Context, level, title string, fields ...string) {
	if n.Cmd == "" {
		return
	}
	args := []string{"-s", level, title}
	for _, f := range fields {
		args = append(args, "-F", f)
	}
	_, _ = run(ctx, nil, n.Cmd, args...)
}

// UsePath exports cfg.Path as $PATH of this process, so timer runs and shell
// runs find the same programs.
func (e *Engine) UsePath() {
	if e.Cfg.Path != "" {
		_ = os.Setenv("PATH", e.Cfg.Path)
	}
}

// New builds the engine with the built-in contracts.
func New(cfg Config) *Engine {
	return &Engine{
		Cfg:    cfg,
		St:     State{Dir: cfg.StateDir, Now: time.Now},
		Tasks:  SzTasks{Cmd: cfg.Commands.Tasks, By: cfg.Assignee},
		Budget: CLIBudget{Cmd: cfg.Commands.Budget, Env: func() []string { return cfg.BudgetEnv(time.Now()) }},
		Units:  Systemd{Cfg: cfg, Now: time.Now},
		Notify: CmdNotifier{Cmd: cfg.Commands.Notify},
		Env:    os.Getenv,
	}
}

// DryRun makes every effect of e a line on w; reads stay real.
func (e *Engine) DryRun(w io.Writer) {
	e.St.Dry = w
	e.Tasks = dryTasks{e.Tasks, w}
	e.Units = dryUnits{e.Units, w}
	e.Notify = dryNotify{w}
}

type dryTasks struct {
	TaskSource
	w io.Writer
}

func (d dryTasks) Set(_ context.Context, id string, fields []string, msg string) error {
	fmt.Fprintf(d.w, "task    %s %s (%s)\n", id, strings.Join(fields, " "), msg)
	return nil
}

type dryUnits struct {
	Units
	w io.Writer
}

func (d dryUnits) Spawn(_ context.Context, j Job) error {
	fmt.Fprintf(d.w, "spawn   %s model=%s effort=%s prompt=%d chars\n", j.Unit, j.Model, j.Effort, len(j.Prompt))
	return nil
}
func (d dryUnits) Stop(_ context.Context, units ...string) error {
	fmt.Fprintf(d.w, "stop    %s\n", strings.Join(units, " "))
	return nil
}
func (d dryUnits) Kick(context.Context) error { fmt.Fprintln(d.w, "kick"); return nil }
func (d dryUnits) Disable(context.Context) error {
	fmt.Fprintln(d.w, "disable timer")
	return nil
}

type dryNotify struct{ w io.Writer }

func (d dryNotify) Notify(_ context.Context, level, title string, fields ...string) {
	fmt.Fprintf(d.w, "notify  [%s] %s %s\n", level, title, strings.Join(fields, " "))
}
