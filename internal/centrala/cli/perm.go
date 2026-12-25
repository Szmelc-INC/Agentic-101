package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/centrala"
)

type permFlags struct {
	base, force bool
	reason, ws  string
}

func (f *permFlags) target(e *Env) (centrala.Target, error) {
	r := e.Root()
	if f.base {
		return r.BaseTarget(), nil
	}
	if f.ws != "" {
		w, err := r.Find(f.ws)
		if err != nil {
			return centrala.Target{}, err
		}
		return centrala.WorkspaceTarget(w), nil
	}
	if w, ok := r.Current(); ok {
		return centrala.WorkspaceTarget(w), nil
	}
	return centrala.Target{}, errors.New("not inside a centrala workspace (use --ws NAME, or --base for the shared base)")
}

func permCmd(e *Env) *cobra.Command {
	var pf permFlags
	cmd := &cobra.Command{
		Use:   "perm",
		Short: "Change THIS session's Claude Code settings (live in ~2 s, logged, undoable)",
		Long: "Edits <workspace>/.claude/settings.local.json, which Claude Code hot-reloads: working dirs,\n" +
			"permission rules, env vars and other keys. Every write is atomic, backed up and logged.\n" +
			"Guardrails (exit code 3 = refused: ask the user instead) refuse: allows that run arbitrary\n" +
			"commands (Bash, Bash(*), wrappers like env/xargs/find/timeout, shells, interpreters, a wildcard\n" +
			"command), blanket Edit/Write and rules reaching ~/.claude, shell rc files or keys; env vars for\n" +
			"auth/secrets/proxies or code injection (PATH, BASH_ENV, LD_*, …); `set` keys outside a reviewed\n" +
			"list; '/' and (without --force) system roots; removing base deny rules.\n" +
			"--base edits <root>/settings.json instead: every session started afterwards.",
		Example: "  centrala perm add-dir /mnt/data -r \"dataset lives there\"\n" +
			"  centrala perm allow 'Bash(docker compose *)' -r \"compose stack\"\n" +
			"  centrala perm env GOFLAGS=-mod=mod\n  centrala perm undo",
	}
	p := cmd.PersistentFlags()
	p.BoolVar(&pf.base, "base", false, "edit the shared base settings (future sessions)")
	p.BoolVar(&pf.force, "force", false, "allow add-dir of a system root (/etc, /usr, …); never '/'")
	p.StringVarP(&pf.reason, "reason", "r", "", "why — recorded in the log (always give one)")
	p.StringVar(&pf.ws, "ws", "", "workspace (default: current)")
	_ = cmd.RegisterFlagCompletionFunc("ws", wsArgs(e))

	for _, op := range centrala.Ops {
		name, usage := op[0], strings.TrimSpace(op[1])
		argName, desc, _ := strings.Cut(usage, " ")
		n := 1
		if name == "set" {
			argName, n = "KEY JSON", 2
			desc = strings.TrimPrefix(strings.TrimSpace(desc), "JSON") + " (reviewed keys: " + strings.Join(centrala.SetAllowed(), ", ") + ")"
		}
		sub := &cobra.Command{
			Use:   name + " " + argName,
			Short: strings.TrimSpace(desc),
			Args:  cobra.ExactArgs(n),
			RunE: func(_ *cobra.Command, args []string) error {
				t, err := pf.target(e)
				if err != nil {
					return err
				}
				line, err := centrala.Apply(t, centrala.Change{Op: name, Args: args, Reason: pf.reason, Force: pf.force}, e.Now())
				if err != nil {
					return err
				}
				if e.JSON {
					return e.PrintJSON(map[string]any{"change": line, "file": t.File, "base": t.Base})
				}
				fmt.Fprintln(e.Out, e.St.Accent.Render("centrala")+" "+line+e.St.Dim.Render("  → "+t.File))
				if t.Base {
					fmt.Fprintln(e.Out, e.St.Dim.Render("base changed: applies to sessions started from now on"))
				}
				return nil
			},
		}
		if name == "add-dir" {
			sub.ValidArgsFunction = func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
				return nil, cobra.ShellCompDirectiveFilterDirs
			}
		} else if name == "rm-dir" || strings.HasPrefix(name, "un") {
			key := map[string]string{"rm-dir": "additionalDirectories", "unallow": "allow", "unask": "ask", "undeny": "deny"}[name]
			sub.ValidArgsFunction = func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
				t, err := pf.target(e)
				if err != nil || len(args) > 0 {
					return nil, cobra.ShellCompDirectiveNoFileComp
				}
				s, _ := centrala.ReadSettings(t.File)
				if name == "unenv" || name == "unset" {
					var out []string
					src := s
					if name == "unenv" {
						src, _ = s["env"].(map[string]any)
					}
					for k := range src {
						out = append(out, k)
					}
					return out, cobra.ShellCompDirectiveNoFileComp
				}
				perms, _ := s["permissions"].(map[string]any)
				var out []string
				if l, ok := perms[key].([]any); ok {
					for _, x := range l {
						out = append(out, fmt.Sprint(x))
					}
				}
				return out, cobra.ShellCompDirectiveNoFileComp
			}
		}
		cmd.AddCommand(sub)
	}

	cmd.AddCommand(&cobra.Command{
		Use:   "show",
		Short: "Print base and session settings",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			r := e.Root()
			base, err := centrala.ReadSettings(r.BaseSettings())
			if err != nil {
				return err
			}
			out := map[string]any{"base": base, "base_file": r.BaseSettings()}
			if t, err := pf.target(e); err == nil && !t.Base {
				local, err := centrala.ReadSettings(t.File)
				if err != nil {
					return err
				}
				out["workspace"], out["workspace_file"] = local, t.File
			}
			if e.JSON {
				return e.PrintJSON(out)
			}
			for _, k := range []string{"base", "workspace"} {
				if v, ok := out[k]; ok {
					fmt.Fprintln(e.Out, e.St.Header.Render(k)+" "+e.St.Dim.Render(fmt.Sprint(out[k+"_file"])))
					_ = e.PrintJSON(v)
				}
			}
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "log",
		Short: "Change history of the target",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			t, err := pf.target(e)
			if err != nil {
				return err
			}
			raw, err := os.ReadFile(t.Log)
			if errors.Is(err, os.ErrNotExist) {
				fmt.Fprintln(e.Out, e.St.Dim.Render("(no changes yet)"))
				return nil
			}
			if err != nil {
				return err
			}
			fmt.Fprint(e.Out, string(raw))
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "undo",
		Short: "Restore the previous version of the target file",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			t, err := pf.target(e)
			if err != nil {
				return err
			}
			name, err := centrala.Undo(t, e.Now())
			if err != nil {
				return err
			}
			fmt.Fprintln(e.Out, e.St.Accent.Render("centrala")+" restored "+name+e.St.Dim.Render("  → "+t.File))
			return nil
		},
	})
	return cmd
}
