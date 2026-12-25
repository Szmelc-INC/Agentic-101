package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/tui"
	"github.com/Szmelc-INC/Agentic-101/internal/centrala"
)

func lsCmd(e *Env) *cobra.Command {
	var all, active, names bool
	cmd := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List workspaces (newest last; last 15 unless -a)",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			ws, err := e.Root().List()
			if err != nil {
				return err
			}
			if active {
				kept := ws[:0]
				for _, w := range ws {
					if w.Status == centrala.StatusActive {
						kept = append(kept, w)
					}
				}
				ws = kept
			}
			hidden := 0
			if !all && len(ws) > 15 {
				hidden, ws = len(ws)-15, ws[len(ws)-15:]
			}
			if names {
				for _, w := range ws {
					fmt.Fprintln(e.Out, w.Name)
				}
				return nil
			}
			if e.JSON {
				if ws == nil {
					ws = []centrala.Workspace{}
				}
				return e.PrintJSON(ws)
			}
			if len(ws) == 0 {
				fmt.Fprintln(e.Out, e.St.Dim.Render("no workspaces yet — start one: centrala \"mission\""))
				return nil
			}
			rows := make([][]string, len(ws))
			for i, w := range ws {
				st := w.Status
				if st == centrala.StatusActive {
					st = e.St.Accent.Render(st)
				} else {
					st = e.St.Dim.Render(st)
				}
				rows[i] = []string{w.Name, st, trunc(oneLine(w.Mission), 60)}
			}
			fmt.Fprint(e.Out, e.St.Table([]string{"WORKSPACE", "STATUS", "MISSION"}, rows, nil))
			if hidden > 0 {
				fmt.Fprintln(e.Out, e.St.Dim.Render(fmt.Sprintf("… %d older (centrala ls -a)", hidden)))
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, "show every workspace")
	cmd.Flags().BoolVar(&active, "active", false, "only active workspaces")
	cmd.Flags().BoolVar(&names, "names", false, "print names only (for scripts and completion)")
	return cmd
}

func resumeCmd(e *Env) *cobra.Command {
	var dry bool
	cmd := &cobra.Command{
		Use:               "resume [WS] [-- CLAUDE-ARGS...]",
		Short:             "Continue the last session of a workspace (default: newest)",
		Long:              "WS = workspace name, a unique substring of it, or - for the newest.",
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: wsArgs(e),
		RunE: func(cmd *cobra.Command, args []string) error {
			pos, extra := splitDash(cmd, args)
			ref := ""
			if len(pos) > 0 {
				ref = pos[0]
			}
			r := e.Root()
			w, err := r.Find(ref)
			if err != nil {
				return err
			}
			cfg, err := r.LoadConfig()
			if err != nil {
				return err
			}
			argv, err := r.Args(cfg, centrala.Launch{WS: w, Continue: true, Extra: extra})
			if err != nil {
				return err
			}
			if dry {
				fmt.Fprintln(e.Out, shellJoin(argv))
				return nil
			}
			if w.Status == centrala.StatusDone {
				fmt.Fprintln(e.Err, e.St.Dim.Render("note: "+w.Name+" is marked done"))
			}
			return e.Exec(argv[0], argv, r.Env(cfg, w), w.Path)
		},
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, "print the claude command instead of running it")
	return cmd
}

// pick resolves an optional WS argument: explicit ref, else current, else newest.
func pick(e *Env, args []string) (centrala.Workspace, error) {
	r := e.Root()
	if len(args) > 0 {
		return r.Find(args[0])
	}
	if w, ok := r.Current(); ok {
		return w, nil
	}
	return r.Find("-")
}

func pathCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:               "path [WS]",
		Short:             "Print a workspace path (current, else newest): cd \"$(centrala path)\"",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: wsArgs(e),
		RunE: func(_ *cobra.Command, args []string) error {
			w, err := pick(e, args)
			if err != nil {
				return err
			}
			fmt.Fprintln(e.Out, w.Path)
			return nil
		},
	}
}

func showCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:               "show [WS]",
		Short:             "Mission, status and session settings of a workspace",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: wsArgs(e),
		RunE: func(_ *cobra.Command, args []string) error {
			w, err := pick(e, args)
			if err != nil {
				return err
			}
			local, err := centrala.ReadSettings(centrala.WorkspaceTarget(w).File)
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(map[string]any{"workspace": w, "settings": local})
			}
			writeShow(e.Out, e, w, local)
			return nil
		},
	}
}

func writeShow(out io.Writer, e *Env, w centrala.Workspace, local map[string]any) {
	fmt.Fprintln(out, e.St.Header.Render(w.Name)+"  "+e.St.Dim.Render(w.Status))
	fmt.Fprintln(out, e.St.Dim.Render("path:          ")+w.Path)
	fmt.Fprintln(out, e.St.Dim.Render("launched from: ")+w.LaunchedFrom)
	fmt.Fprintln(out, "\n"+w.Mission)
	if s := settingsSummary(local); s != "" {
		fmt.Fprintln(out, "\n"+e.St.Dim.Render("session settings: ")+s)
	}
}

// settingsSummary is a one-line digest of what the session added itself.
func settingsSummary(s map[string]any) string {
	var parts []string
	if p, ok := s["permissions"].(map[string]any); ok {
		for _, k := range []string{"additionalDirectories", "allow", "ask", "deny"} {
			if l, ok := p[k].([]any); ok && len(l) > 0 {
				items := make([]string, len(l))
				for i, x := range l {
					items[i] = fmt.Sprint(x)
				}
				parts = append(parts, k+"="+strings.Join(items, ","))
			}
		}
	}
	if env, ok := s["env"].(map[string]any); ok {
		var ks []string
		for k := range env {
			if k != "CENTRALA_WS" && k != "CENTRALA_ROOT" {
				ks = append(ks, k)
			}
		}
		if len(ks) > 0 {
			parts = append(parts, "env="+strings.Join(ks, ","))
		}
	}
	return strings.Join(parts, "  ")
}

func doneCmd(e *Env) *cobra.Command {
	var ref string
	cmd := &cobra.Command{
		Use:   "done [NOTE...]",
		Short: "Mark the current workspace done (status + finished + outcome note in MISSION.md)",
		Args:  cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			r := e.Root()
			var w centrala.Workspace
			var err error
			if ref != "" {
				w, err = r.Find(ref)
			} else if cur, ok := r.Current(); ok {
				w = cur
			} else {
				err = errors.New("not inside a centrala workspace (use --ws NAME)")
			}
			if err != nil {
				return err
			}
			if err := centrala.MarkDone(w, strings.Join(args, " "), e.Now()); err != nil {
				return err
			}
			fmt.Fprintln(e.Out, e.St.Accent.Render("centrala")+" "+w.Name+" marked done")
			return nil
		},
	}
	cmd.Flags().StringVar(&ref, "ws", "", "workspace (default: current)")
	_ = cmd.RegisterFlagCompletionFunc("ws", wsArgs(e))
	return cmd
}

func initCmd(e *Env) *cobra.Command {
	var o centrala.InitOptions
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create the centrala root: base settings, CLAUDE.md, GOALS.md, git repo, trust",
		Long: "Writes <root>/settings.json (working dirs: home, /tmp and every --dir; deny rules for key\n" +
			"material; allow `centrala`/`hq`), CLAUDE.md (the rules sessions follow), GOALS.md and a git\n" +
			"repo (trust is keyed on the repo root, so one trust covers every workspace). Existing\n" +
			"settings.json/CLAUDE.md are kept unless --force. --trust marks the root trusted in\n" +
			"~/.claude.json once (otherwise accept the trust dialog on the first launch).",
		Example: "  centrala init --trust --dir /mnt/data --preload ~/.myhelpers.sh\n" +
			"  centrala init --memory ~/.claude/projects/-home-me/memory --mode auto",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			done, err := e.Root().Init(o)
			if e.JSON {
				_ = e.PrintJSON(map[string]any{"actions": done, "error": errString(err)})
				return err
			}
			for _, d := range done {
				fmt.Fprintln(e.Out, e.St.Accent.Render("•")+" "+d)
			}
			return err
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&o.Dirs, "dir", nil, "extra working dir (repeatable)")
	f.StringVar(&o.Memory, "memory", "", "autoMemoryDirectory shared by all workspaces")
	f.StringArrayVar(&o.Preload, "preload", nil, "file sourced before every Bash call, e.g. shell helpers (repeatable)")
	f.StringVar(&o.Mode, "mode", "", "permissions.defaultMode (auto, acceptEdits, …)")
	f.StringVar(&o.Shell, "shell", "", "Bash tool shell (default: bash if present; none = don't set)")
	f.BoolVar(&o.Trust, "trust", false, "mark the root trusted in ~/.claude.json")
	f.BoolVar(&o.Force, "force", false, "overwrite settings.json and CLAUDE.md")
	_ = cmd.MarkFlagDirname("dir")
	return cmd
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func doctorCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check the setup (claude, root, base settings, git root, trust, shell, hq)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			r := e.Root()
			cfg, err := r.LoadConfig()
			if err != nil {
				return err
			}
			checks := r.Doctor(cfg)
			bad := 0
			for _, c := range checks {
				if !c.OK {
					bad++
				}
			}
			if e.JSON {
				_ = e.PrintJSON(checks)
			} else {
				for _, c := range checks {
					mark := e.St.Accent.Render("✓")
					if !c.OK {
						mark = e.St.Danger.Render("✗")
					}
					fmt.Fprintf(e.Out, "%s %-16s %s\n", mark, c.Name, e.St.Dim.Render(c.Detail))
				}
			}
			if bad > 0 {
				return fmt.Errorf("%d check(s) failed", bad)
			}
			return nil
		},
	}
}

const shellInitZsh = `# centrala shell init (zsh): eval "$(centrala shell-init zsh)"
alias hq=centrala
hqcd() { cd -- "$(command centrala path "$@")" || return; }
if (( $+functions[compdef] )); then
  source <(command centrala completion zsh)
  _hqcd() { local -a ws; ws=(${(f)"$(command centrala ls -a --names 2>/dev/null)"}); compadd -a ws; }
  compdef _hqcd hqcd
fi
`

const shellInitBash = `# centrala shell init (bash): eval "$(centrala shell-init bash)"
alias hq=centrala
hqcd() { cd -- "$(command centrala path "$@")" || return; }
if [[ $(type -t complete) == builtin ]]; then
  source <(command centrala completion bash)
fi
`

const shellInitFish = `# centrala shell init (fish): centrala shell-init fish | source
alias hq centrala
function hqcd; cd (command centrala path $argv); end
command centrala completion fish | source
`

func shellInitCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:       "shell-init zsh|bash|fish",
		Short:     "Print the hq alias, hqcd function and completion wiring for your shell rc",
		Example:   "  echo 'eval \"$(centrala shell-init zsh)\"' >> ~/.zshrc\n  centrala shell-init fish | source",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"zsh", "bash", "fish"},
		RunE: func(_ *cobra.Command, args []string) error {
			s, ok := map[string]string{"zsh": shellInitZsh, "bash": shellInitBash, "fish": shellInitFish}[args[0]]
			if !ok {
				return fmt.Errorf("unsupported shell %q (zsh, bash, fish)", args[0])
			}
			fmt.Fprint(e.Out, s)
			return nil
		},
	}
}

func tuiCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "tui",
		Short: "Browse workspaces in the agentic TUI (enter resumes, d marks done)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			root, _ := os.Getwd()
			return tui.Run(tui.Options{Root: root, Refresh: 30 * time.Second, St: e.St, NoColor: e.NoColor || os.Getenv("NO_COLOR") != "", Tab: "centrala"})
		},
	}
}

// hookCmd backs the Claude Code plugin hooks.
func hookCmd(e *Env) *cobra.Command {
	cmd := &cobra.Command{Use: "hook", Short: "Claude Code hook entry points (used by the centrala plugin)", Hidden: true}
	cmd.AddCommand(&cobra.Command{
		Use:   "session-start",
		Short: "Print workspace context for a SessionStart hook (silent outside workspaces)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			_, _ = io.Copy(io.Discard, os.Stdin) // hook payload: not needed
			w, ok := e.Root().Current()
			if !ok {
				return nil
			}
			local, _ := centrala.ReadSettings(centrala.WorkspaceTarget(w).File)
			fmt.Fprintf(e.Out, "Centrala workspace %s (status %s, launched from %s).\n", w.Path, w.Status, w.LaunchedFrom)
			fmt.Fprintf(e.Out, "Mission: %s\n", w.Mission)
			if s := settingsSummary(local); s != "" {
				fmt.Fprintf(e.Out, "Session settings added so far: %s\n", s)
			}
			fmt.Fprintf(e.Out, "Self-config: `centrala perm add-dir|allow|ask|deny|env|set … -r why` (live, logged, `centrala perm undo`). Finish with `centrala done \"outcome\"`. Rules: %s.\n",
				filepath.Join(e.Root().Path(), "CLAUDE.md"))
			return nil
		},
	})
	return cmd
}
