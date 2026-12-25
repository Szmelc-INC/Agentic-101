// Package cli is the `centrala` command tree (alias `hq`).
package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	bconfig "github.com/Szmelc-INC/Agentic-101/internal/budget/config"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/ui"
	"github.com/Szmelc-INC/Agentic-101/internal/centrala"
)

// Version is set by -ldflags "-X .../centrala/cli.Version=...".
var Version = "dev"

// Env is shared by all commands.
type Env struct {
	RootDir string // --root (default $CENTRALA_ROOT or ~/.centrala)
	JSON    bool
	NoColor bool
	Out     io.Writer
	Err     io.Writer
	St      ui.Styles
	Now     func() time.Time
	// Exec replaces the process (tests swap it).
	Exec func(argv0 string, argv, env []string, dir string) error
}

// Root resolves --root.
func (e *Env) Root() centrala.Root {
	if e.RootDir != "" {
		return centrala.Root(e.RootDir)
	}
	return centrala.DefaultRoot()
}

// PrintJSON writes v indented to Out.
func (e *Env) PrintJSON(v any) error {
	enc := json.NewEncoder(e.Out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// execHook replaces Env.Exec in tests.
var execHook func(argv0 string, argv, env []string, dir string) error

func execReplace(argv0 string, argv, env []string, dir string) error {
	if err := os.Chdir(dir); err != nil {
		return err
	}
	return syscall.Exec(argv0, argv, env)
}

// launchFlags are shared by the bare command and `new`.
type launchFlags struct {
	slug, model, effort string
	bg, dryRun          bool
}

func (f *launchFlags) bind(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVarP(&f.slug, "slug", "s", "", "workspace slug (default: from the mission)")
	fl.StringVarP(&f.model, "model", "m", "", "claude --model (opus, sonnet, haiku, …)")
	fl.StringVarP(&f.effort, "effort", "e", "", "claude --effort (low … max)")
	fl.BoolVar(&f.bg, "bg", false, "start in the background (claude agents / claude attach ID)")
	fl.BoolVar(&f.dryRun, "dry-run", false, "create nothing; print the claude command that would run")
	cmd.Flags().SetInterspersed(false) // words after the mission belong to it
}

// NewRoot builds the command tree.
func NewRoot(out, errw io.Writer) *cobra.Command {
	e := &Env{Out: out, Err: errw, Now: time.Now, Exec: execReplace}
	if execHook != nil {
		e.Exec = execHook
	}
	var lf launchFlags
	root := &cobra.Command{
		Use:   "centrala [flags] [MISSION...] [-- CLAUDE-ARGS...]",
		Short: "Launch central Claude Code sessions: any mission, from anywhere, one workspace each",
		Long: "centrala (alias hq) starts a Claude Code session in a fresh workspace under ~/.centrala/ws\n" +
			"with wide working dirs, a quiet shell and settings the agent may tune itself (`centrala perm`).\n" +
			"First run: `centrala init --trust`. Shell alias + completion: eval \"$(centrala shell-init zsh)\".",
		Example: "  hq \"clean up the media folder and write a report\"\n" +
			"  hq -m sonnet -e high --bg \"bump all Go deps in ~/code/*\"\n" +
			"  hq ls · hq resume · hq perm add-dir /mnt/data -r \"dataset lives there\"",
		Args:          cobra.ArbitraryArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       Version,
		PersistentPreRun: func(*cobra.Command, []string) {
			if e.NoColor || !ui.ColorWanted() {
				ui.DisableColor()
			}
			e.St = ui.New(bconfig.Default().Colors)
		},
		RunE: func(cmd *cobra.Command, args []string) error { return runNew(e, cmd, args, lf) },
	}
	lf.bind(root)
	root.SetOut(out)
	root.SetErr(errw)
	pf := root.PersistentFlags()
	pf.StringVar(&e.RootDir, "root", "", "centrala root (default $CENTRALA_ROOT or ~/.centrala)")
	pf.BoolVar(&e.JSON, "json", false, "print JSON instead of text")
	pf.BoolVar(&e.NoColor, "no-color", false, "disable colors (also NO_COLOR)")
	for _, f := range []func(*Env) *cobra.Command{newCmd, lsCmd, resumeCmd, pathCmd, showCmd, doneCmd, permCmd, initCmd, doctorCmd, shellInitCmd, tuiCmd, hookCmd} {
		root.AddCommand(f(e))
	}
	root.CompletionOptions.DisableDefaultCmd = true
	root.AddCommand(completionCmd(root))
	ui.StyleHelp(root)
	return root
}

// completionCmd is cobra's completion plus bindings for the hq alias/symlink.
func completionCmd(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use:       "completion zsh|bash|fish",
		Short:     "Shell completion script (also completes hq)",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"zsh", "bash", "fish"},
		RunE: func(cmd *cobra.Command, args []string) error {
			var b strings.Builder
			switch args[0] {
			case "zsh":
				if err := root.GenZshCompletion(&b); err != nil {
					return err
				}
				out := strings.Replace(b.String(), "#compdef centrala\n", "#compdef centrala hq\n", 1)
				out += "compdef _centrala hq\n"
				_, err := io.WriteString(cmd.OutOrStdout(), out)
				return err
			case "bash":
				if err := root.GenBashCompletionV2(&b, true); err != nil {
					return err
				}
				b.WriteString("complete -o default -F __start_centrala hq\n")
			case "fish":
				if err := root.GenFishCompletion(&b, true); err != nil {
					return err
				}
				b.WriteString("complete -c hq -w centrala\n")
			default:
				return fmt.Errorf("unsupported shell %q (zsh, bash, fish)", args[0])
			}
			_, err := io.WriteString(cmd.OutOrStdout(), b.String())
			return err
		},
	}
}

// Execute runs the CLI and returns the exit code.
func Execute() int {
	if err := NewRoot(os.Stdout, os.Stderr).Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "centrala:", err)
		if errors.Is(err, centrala.ErrRefused) {
			return 3
		}
		return 1
	}
	return 0
}

// splitDash separates mission words from claude pass-through args.
func splitDash(cmd *cobra.Command, args []string) (before, after []string) {
	if i := cmd.ArgsLenAtDash(); i >= 0 {
		return args[:i], args[i:]
	}
	// SetInterspersed(false) keeps a literal "--" in args after the first word.
	for i, a := range args {
		if a == "--" {
			return args[:i], args[i+1:]
		}
	}
	return args, nil
}

func newCmd(e *Env) *cobra.Command {
	var lf launchFlags
	cmd := &cobra.Command{
		Use:   "new [flags] [MISSION...] [-- CLAUDE-ARGS...]",
		Short: "New workspace + claude in it (same as bare centrala; use when the mission starts with a subcommand name)",
		Args:  cobra.ArbitraryArgs,
		RunE:  func(cmd *cobra.Command, args []string) error { return runNew(e, cmd, args, lf) },
	}
	lf.bind(cmd)
	return cmd
}

func runNew(e *Env, cmd *cobra.Command, args []string, lf launchFlags) error {
	words, extra := splitDash(cmd, args)
	mission := strings.TrimSpace(strings.Join(words, " "))
	if lf.bg && mission == "" {
		return errors.New("--bg needs a mission (a background session must have something to do)")
	}
	r := e.Root()
	if _, err := os.Stat(r.BaseSettings()); err != nil && !lf.dryRun {
		return fmt.Errorf("%s missing: run `centrala init --trust` first", r.BaseSettings())
	}
	cfg, err := r.LoadConfig()
	if err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	slug := lf.slug
	if slug == "" {
		slug = mission
	}
	var ws centrala.Workspace
	if lf.dryRun {
		ws = centrala.Workspace{Name: e.Now().Format("20060102-1504") + "-" + centrala.Slugify(slug), LaunchedFrom: cwd}
		ws.Path = r.WSDir() + "/" + ws.Name
	} else if ws, err = r.Create(slug, mission, cwd, e.Now()); err != nil {
		return err
	}
	argv, err := r.Args(cfg, centrala.Launch{WS: ws, Prompt: mission, Model: lf.model, Effort: lf.effort, BG: lf.bg, Extra: extra})
	if err != nil {
		return err
	}
	if lf.dryRun {
		if e.JSON {
			return e.PrintJSON(map[string]any{"workspace": ws.Path, "argv": argv})
		}
		fmt.Fprintln(e.Out, e.St.Dim.Render("workspace ")+ws.Path)
		fmt.Fprintln(e.Out, shellJoin(argv))
		return nil
	}
	fmt.Fprintln(e.Err, e.St.Accent.Render("centrala")+" workspace "+ws.Path)
	return e.Exec(argv[0], argv, r.Env(cfg, ws), ws.Path)
}

func shellJoin(argv []string) string {
	out := make([]string, len(argv))
	for i, a := range argv {
		if a != "" && strings.IndexFunc(a, func(r rune) bool {
			return !(r == '-' || r == '/' || r == '.' || r == ':' || r == '_' || r == '=' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'))
		}) < 0 {
			out[i] = a
		} else {
			out[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(out, " ")
}

// wsArgs completes workspace names.
func wsArgs(e *Env) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		all, _ := e.Root().List()
		out := make([]string, 0, len(all))
		for i := len(all) - 1; i >= 0; i-- {
			w := all[i]
			out = append(out, w.Name+"\t"+w.Status+": "+trunc(oneLine(w.Mission), 50))
		}
		return out, cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveKeepOrder
	}
}

func oneLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
