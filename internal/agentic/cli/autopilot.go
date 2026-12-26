package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/autopilot"
)

func init() { Register(75, autopilotCmd) }

// workerEnv marks the hooks of an autopilot worker; it holds the task id.
const workerEnv = "SZ_AUTOPILOT"

func openAutopilot() (*autopilot.Engine, error) {
	cfg, err := autopilot.LoadConfig(autopilot.ConfigPath())
	if err != nil {
		return nil, err
	}
	e := autopilot.New(cfg)
	e.UsePath()
	return e, e.St.Init()
}

// withAutopilot adapts a function over the engine to cobra.
func withAutopilot(f func(*cobra.Command, *autopilot.Engine, []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		ap, err := openAutopilot()
		if err != nil {
			return err
		}
		return f(cmd, ap, args)
	}
}

func autopilotCmd(e *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "autopilot",
		Aliases: []string{"ap"},
		Short:   "Unattended worker pool over a task queue, sized by the budget plan",
		Long: "A systemd timer runs `agentic autopilot tick` every minute. A tick reads the budget\n" +
			"plan, enforces the hold and kill limits, ranks the queue once per 5h window and starts\n" +
			"workers for the best tasks. Tasks come from a `sz`-compatible CLI (tag `autopilot`).\n\n" +
			"Without a subcommand it prints the status.\n" +
			"Config: " + "<config>/agentic/autopilot.json, prompts: <config>/agentic/autopilot/prompts/*.md\n" +
			"(docs/agentic-autopilot.md).",
		Example: "  agentic autopilot\n  agentic autopilot tick --dry-run\n  agentic autopilot mode AUTO\n  agentic autopilot rank show --all",
		Args:    cobra.NoArgs,
		RunE:    withAutopilot(func(cmd *cobra.Command, ap *autopilot.Engine, _ []string) error { return apStatus(e, cmd, ap) }),
	}
	cmd.AddCommand(
		&cobra.Command{Use: "status", Short: "Plan, limits, running workers, queue, log tail", Args: cobra.NoArgs, RunE: cmd.RunE},
		apTick(e), apRank(e), apScore(e), apEscalate(e), apWait(e), apMode(e), apMax(e), apUntil(e), apTrickle(e), apRegulate(e),
		&cobra.Command{Use: "stop", Aliases: []string{"pause"}, Short: "Pause spawning (running workers finish their task)", Args: cobra.NoArgs,
			RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, _ []string) error {
				if err := ap.Pause(); err != nil {
					return err
				}
				return say(e, "autopilot: spawning paused (workers finish their task)")
			})},
		&cobra.Command{Use: "start", Aliases: []string{"resume"}, Short: "Resume spawning and run a tick", Args: cobra.NoArgs,
			RunE: withAutopilot(func(cmd *cobra.Command, ap *autopilot.Engine, _ []string) error {
				if err := ap.Resume(cmd.Context()); err != nil {
					return err
				}
				return say(e, "autopilot: on")
			})},
		&cobra.Command{Use: "kick", Short: "Run a tick now, through its systemd unit", Args: cobra.NoArgs,
			RunE: withAutopilot(func(cmd *cobra.Command, ap *autopilot.Engine, _ []string) error { return ap.Units.Kick(cmd.Context()) })},
		apKill(e), apConfig(e), apPrompt(e), apHook(e), apEnded(),
	)
	return cmd
}

func say(e *Env, format string, a ...any) error {
	_, err := fmt.Fprintf(e.Out, format+"\n", a...)
	return err
}

func apTick(e *Env) *cobra.Command {
	var dry bool
	cmd := &cobra.Command{
		Use:     "tick",
		Short:   "One scheduling pass (called by the timer)",
		Long:    "One scheduling pass. A second tick at the same time does nothing. --dry-run prints every\ndecision (spawns, task updates, state files, log lines) without doing any of it.",
		Example: "  agentic autopilot tick --dry-run",
		Args:    cobra.NoArgs,
		RunE: withAutopilot(func(cmd *cobra.Command, ap *autopilot.Engine, _ []string) error {
			if dry {
				ap.DryRun(e.Out)
			}
			return ap.Tick(cmd.Context())
		}),
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, "print the decisions, change nothing")
	return cmd
}

func apRegulate(e *Env) *cobra.Command {
	var dry bool
	cmd := &cobra.Command{
		Use:   "regulate",
		Short: "Run the pace regulator now (tick runs it every regulate_every_s)",
		Long: "Measures the 5h burn rate since the last sample, projects u5 at the 5h reset and moves the\n" +
			"worker cap and mode one step on the ladder (0×NORMAL, 1×NORMAL, 1×HIGH, 2×HIGH, 3×HIGH, 4×HIGH)\n" +
			"towards min(land5, what the 7d remainder needs). It overrides a manual `max`/`mode` at its next run;\n" +
			"set limits.regulate_every_s to 0 to turn it off.",
		Example: "  agentic autopilot regulate --dry-run",
		Args:    cobra.NoArgs,
		RunE: withAutopilot(func(cmd *cobra.Command, ap *autopilot.Engine, _ []string) error {
			if dry {
				ap.DryRun(e.Out)
			}
			d, err := ap.RegulateNow(cmd.Context())
			if err != nil {
				return err
			}
			return say(e, "regulate: %s", d)
		}),
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, "print the decision, change nothing")
	return cmd
}

func apRank(e *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rank",
		Short: "Start the ranker now (it also runs once per 5h window)",
		Args:  cobra.NoArgs,
		RunE: withAutopilot(func(cmd *cobra.Command, ap *autopilot.Engine, _ []string) error {
			if err := ap.RankNow(cmd.Context()); err != nil {
				return err
			}
			return say(e, "ranker started")
		}),
	}
	var all bool
	show := &cobra.Command{
		Use:   "show",
		Short: "Print the scored queue, best first",
		Long: "Order: resumed tasks, top tags, score = U*V*I / (C*R), priority. U = 1 + open tasks that\n" +
			"depend on it (max 5); V I C R (1-5) come from `autopilot score`, unscored tasks get\n" +
			"defaults from their priority.",
		Args: cobra.NoArgs,
		RunE: withAutopilot(func(cmd *cobra.Command, ap *autopilot.Engine, _ []string) error {
			q, err := ap.Queue(cmd.Context(), all)
			if err != nil {
				return err
			}
			if e.JSON {
				if q == nil {
					q = []autopilot.Item{}
				}
				return e.PrintJSON(q)
			}
			var rows [][]string
			for _, i := range q {
				at := "unscored"
				if i.At > 0 {
					at = time.Unix(i.At, 0).Format("01-02 15:04")
				}
				rows = append(rows, []string{i.ID, fmt.Sprintf("t%d", i.Tier), strconv.FormatFloat(i.Rank, 'f', -1, 64),
					fmt.Sprintf("U%d V%d I%d C%d R%d", i.U, i.V, i.I, i.C, i.R), at, i.Updated, runes(i.Title, 60)})
			}
			_, err = io.WriteString(e.Out, e.St.Table([]string{"ID", "TIER", "SCORE", "RAPID", "SCORED", "UPDATED", "TITLE"}, rows, map[int]bool{2: true}))
			return err
		}),
	}
	show.Flags().BoolVar(&all, "all", false, "also tasks whose dependencies are still open")
	cmd.AddCommand(show)
	return cmd
}

func runes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func apScore(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:     "score ID V I C R [why]",
		Short:   "Store the ranker's score of one task (1-5 each)",
		Long:    "V = value, I = interface stability it locks, C = cost, R = rework risk. Stored in the state\ndirectory; the task itself is not changed.",
		Example: `  agentic autopilot score T-0042 5 4 2 1 "unblocks three others"`,
		Args:    cobra.RangeArgs(5, 6),
		RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, a []string) error {
			var n [4]int
			for i := range n {
				v, err := strconv.Atoi(a[i+1])
				if err != nil {
					return fmt.Errorf("%q: V I C R must be 1-5", a[i+1])
				}
				n[i] = v
			}
			if err := ap.St.SetScore(a[0], autopilot.Score{V: n[0], I: n[1], C: n[2], R: n[3]}, strings.Join(a[5:], " ")); err != nil {
				return err
			}
			return say(e, "%s scored", a[0])
		}),
	}
}

func apEscalate(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:     "escalate ID EFFORT [why]",
		Short:   "Run a task at another effort next time (low, medium, high, xhigh)",
		Example: `  agentic autopilot escalate T-0042 xhigh "race condition, needs design"`,
		Args:    cobra.RangeArgs(2, 3),
		ValidArgsFunction: func(_ *cobra.Command, a []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(a) == 1 {
				return autopilot.Efforts, cobra.ShellCompDirectiveNoFileComp
			}
			return nil, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, a []string) error {
			if err := ap.Escalate(a[0], a[1], strings.Join(a[2:], " ")); err != nil {
				return err
			}
			return say(e, "%s: next run at effort %s", a[0], a[1])
		}),
	}
}

func apWait(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:     "wait ID UNIT",
		Short:   "Park a task until a systemd user unit has ended",
		Long:    "For long jobs: the worker starts the job as its own unit, parks the task and exits. The\ntask returns to the queue once the unit is no longer active.",
		Example: "  systemd-run --user --unit=apjob-T-0042-scan ./scan.sh\n  agentic autopilot wait T-0042 apjob-T-0042-scan",
		Args:    cobra.ExactArgs(2),
		RunE: withAutopilot(func(cmd *cobra.Command, ap *autopilot.Engine, a []string) error {
			u, err := ap.Park(cmd.Context(), a[0], a[1])
			if err != nil {
				return err
			}
			return say(e, "%s parked until %s ends", a[0], u)
		}),
	}
}

func apKill(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "kill ID",
		Short: "Stop one running worker (its task stays in the queue)",
		Args:  cobra.ExactArgs(1),
		ValidArgsFunction: func(cmd *cobra.Command, a []string, _ string) ([]string, cobra.ShellCompDirective) {
			var ids []string
			if ap, err := openAutopilot(); err == nil && len(a) == 0 {
				for _, w := range ap.Workers(cmd.Context()) {
					ids = append(ids, w.ID)
				}
			}
			return ids, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: withAutopilot(func(cmd *cobra.Command, ap *autopilot.Engine, a []string) error {
			if err := ap.StopWorker(cmd.Context(), a[0]); err != nil {
				return err
			}
			return say(e, "stopping %s", a[0])
		}),
	}
}

func apMode(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "mode [AUTO|ECO|NORMAL|HIGH|MAX]",
		Short: "Show or set the base model and effort of workers",
		Long: "  ECO     low effort, eco model\n  NORMAL  medium effort, normal model\n  HIGH    high effort, high model\n" +
			"  MAX     high model, effort from the budget tier\n  AUTO    follows the budget tier\n\n" +
			"Past the spawn stop every mode drops to NORMAL, near the end of the window to ECO.",
		Args:      cobra.MatchAll(cobra.MaximumNArgs(1)),
		ValidArgs: autopilot.Modes,
		RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, a []string) error {
			if len(a) == 1 {
				if err := ap.SetMode(a[0]); err != nil {
					return err
				}
			}
			return say(e, "mode: %s", ap.Mode())
		}),
	}
}

func apMax(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "max [N]",
		Short: "Show or set the worker cap",
		Args:  cobra.MaximumNArgs(1),
		RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, a []string) error {
			if len(a) == 1 {
				n, err := strconv.Atoi(a[0])
				if err != nil {
					return fmt.Errorf("max: %q is not a number", a[0])
				}
				if err := ap.SetMax(n); err != nil {
					return err
				}
			}
			return say(e, "worker cap: %d", ap.MaxWorkers())
		}),
	}
}

func apUntil(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:     "until [EPOCH|DATE|clear]",
		Short:   "Show or set when the autopilot turns its timer off",
		Example: "  agentic autopilot until '2027-01-03 04:00'\n  agentic autopilot until clear",
		Args:    cobra.MaximumNArgs(1),
		RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, a []string) error {
			if len(a) == 1 {
				t, err := parseUntil(a[0])
				if err != nil {
					return err
				}
				if err := ap.SetUntil(t); err != nil {
					return err
				}
			}
			if u := ap.St.Int("until", 0); u > 0 {
				return say(e, "%s", time.Unix(u, 0).Format("2006-01-02 15:04"))
			}
			return say(e, "none")
		}),
	}
}

func parseUntil(s string) (time.Time, error) {
	if s == "clear" {
		return time.Time{}, nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
		return time.Unix(n, 0), nil
	}
	for _, l := range []string{"2006-01-02 15:04", time.DateOnly} {
		if t, err := time.ParseInLocation(l, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("until %q: want an epoch, YYYY-MM-DD [HH:MM] or clear", s)
}

func apTrickle(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:       "trickle [on|off]",
		Short:     "Show or switch the trickle phase",
		Long:      "Past the spawn stop, once all regular workers ended, one small worker at a time uses up the\nrest of the 5h window. `off` lasts until the next 5h reset.",
		Args:      cobra.MatchAll(cobra.MaximumNArgs(1), cobra.OnlyValidArgs),
		ValidArgs: []string{"on", "off"},
		RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, a []string) error {
			if len(a) == 1 {
				if err := ap.SetTrickle(a[0] == "on"); err != nil {
					return err
				}
			}
			if ap.St.Has("trickle-off") {
				return say(e, "trickle: off")
			}
			return say(e, "trickle: on")
		}),
	}
}

func apConfig(e *Env) *cobra.Command {
	var initFile bool
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Print the effective config, or write a default file (--init)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			p := autopilot.ConfigPath()
			if initFile {
				if _, err := os.Stat(p); err == nil {
					return errors.New("refusing to overwrite " + p)
				}
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					return err
				}
				f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
				if err != nil {
					return err
				}
				defer f.Close()
				if err := (&Env{Out: f}).PrintJSON(autopilot.DefaultConfig()); err != nil {
					return err
				}
				return say(e, "wrote %s", p)
			}
			cfg, err := autopilot.LoadConfig(p)
			if err != nil {
				return err
			}
			fmt.Fprintln(e.Err, "# "+p)
			return e.PrintJSON(cfg)
		},
	}
	cmd.Flags().BoolVar(&initFile, "init", false, "write the defaults to the config file")
	return cmd
}

func apPrompt(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:       "prompt NAME",
		Short:     "Print a prompt template (worker, trickle, curator, ranker) to copy and adapt",
		Example:   "  agentic autopilot prompt worker > ~/.config/agentic/autopilot/prompts/worker.md",
		Args:      cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		ValidArgs: autopilot.PromptNames,
		RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, a []string) error {
			text, from, err := ap.Cfg.PromptSource(a[0])
			if err != nil {
				return err
			}
			if _, err := ap.Cfg.Prompt(a[0], autopilot.PromptData{ID: "T-0001"}); err != nil {
				return err // broken override
			}
			fmt.Fprintln(e.Err, "# "+from)
			_, err = io.WriteString(e.Out, text)
			return err
		}),
	}
}

func apHook(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "hook pre|EVENT",
		Short: "Claude Code hook of a worker (does nothing outside the autopilot)",
		Long: "`hook pre` is the PreToolUse hook: during a budget hold it refuses everything but checkpoint\n" +
			"commands (exit code 2). Any other event, e.g. `hook stop`, is logged and runs a tick.\n" +
			"Workers are recognized by $" + workerEnv + ".",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, a []string) error {
			worker := os.Getenv(workerEnv)
			if worker == "" {
				return nil
			}
			ap, err := openAutopilot()
			if err != nil {
				return err
			}
			if a[0] != "pre" {
				return ap.HookEvent(cmd.Context(), worker, a[0])
			}
			if no := ap.HookPre(worker, cmd.InOrStdin()); no != "" {
				fmt.Fprintln(e.Err, no)
				return ExitError{Code: 2} // the only code that blocks a tool call
			}
			return nil
		},
	}
}

func apEnded() *cobra.Command {
	return &cobra.Command{
		Use:    "ended ID",
		Short:  "Record the end of a worker (systemd ExecStopPost)",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: withAutopilot(func(cmd *cobra.Command, ap *autopilot.Engine, a []string) error {
			return ap.Ended(cmd.Context(), a[0], os.Getenv("SERVICE_RESULT"))
		}),
	}
}

func apStatus(e *Env, cmd *cobra.Command, ap *autopilot.Engine) error {
	v := ap.Look(cmd.Context(), 5)
	if e.JSON {
		return e.PrintJSON(v)
	}
	_, err := io.WriteString(e.Out, autopilot.Render(e.St, ap.Cfg, v, 15))
	return err
}
