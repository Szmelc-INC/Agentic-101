package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
)

// Seams for tests: nothing in the test suite may run a real install or binary.
var (
	// runShell runs one install command line with `sh -c`.
	runShell = func(ctx context.Context, line string, out, errw io.Writer) error {
		c := exec.CommandContext(ctx, "sh", "-c", line)
		c.Stdout, c.Stderr, c.Stdin = out, errw, os.Stdin
		return c.Run()
	}
	// binVersion returns the first line of `<bin> --version` (3 s timeout).
	binVersion = func(bin string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, bin, "--version")
		c.WaitDelay = 500 * time.Millisecond // children may hold the pipe open
		b, err := c.Output()
		if ctx.Err() != nil {
			return "", errors.New("timed out after 3s")
		}
		if err != nil {
			return "", err
		}
		line, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
		return line, nil
	}
)

type installMethodInfo struct {
	ID        string `json:"id"`
	Command   string `json:"command"`
	Needs     string `json:"needs"`
	Available bool   `json:"available"` // Needs is on PATH
}

type harnessDetail struct {
	harnessInfo
	Bin     string              `json:"bin"`
	BinPath string              `json:"bin_path,omitempty"`
	Version string              `json:"version,omitempty"`
	Docs    string              `json:"docs"`
	Install []installMethodInfo `json:"install"`
}

func installMethods(h harness.Harness) []installMethodInfo {
	out := make([]installMethodInfo, 0, len(h.Install))
	for _, m := range h.Install {
		_, err := exec.LookPath(m.Needs)
		out = append(out, installMethodInfo{ID: m.ID, Command: m.Command, Needs: m.Needs, Available: err == nil})
	}
	return out
}

func compHarnessNames(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return harness.Names(), cobra.ShellCompDirectiveNoFileComp
}

func harnessInfoCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:               "info <harness>",
		Short:             "Config paths, detection, binary version and install commands of one harness",
		Example:           "  agentic harness info codex\n  agentic harness info claude-code --json",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: compHarnessNames,
		RunE: func(_ *cobra.Command, args []string) error {
			h, err := harness.Get(args[0])
			if err != nil {
				return err
			}
			home, err := harness.Home()
			if err != nil {
				return err
			}
			base, err := infoFor(h, home)
			if err != nil {
				return err
			}
			d := harnessDetail{harnessInfo: base, Bin: h.Bin, Docs: h.Docs, Install: installMethods(h)}
			var verErr string
			if h.Bin != "" {
				if p, err := exec.LookPath(h.Bin); err == nil {
					d.BinPath = p
					if d.Version, err = binVersion(p); err != nil {
						verErr = err.Error()
					}
				}
			}
			if e.JSON {
				return e.PrintJSON(d)
			}
			s := e.St
			fmt.Fprintf(e.Out, "%s  %s\n", s.Header.Render(h.Name), s.Dim.Render(h.Docs))
			fmt.Fprintf(e.Out, "  detected  %s\n", yesNo(e, d.Detected))
			switch {
			case d.BinPath == "":
				fmt.Fprintf(e.Out, "  binary    %s %s\n", h.Bin, s.Dim.Render("(not on PATH)"))
			case verErr != "":
				fmt.Fprintf(e.Out, "  binary    %s  %s\n", d.BinPath, s.Danger.Render("--version: "+verErr))
			default:
				fmt.Fprintf(e.Out, "  binary    %s  %s\n", d.BinPath, s.Silver.Render(d.Version))
			}
			fmt.Fprintf(e.Out, "  files     %d captured\n", d.Files)
			fmt.Fprintf(e.Out, "  paths\n")
			for _, p := range d.Paths {
				mark := s.Dim.Render("  ")
				for _, q := range d.Present {
					if q == p {
						mark = s.Accent.Render("* ")
					}
				}
				fmt.Fprintf(e.Out, "    %s~/%s\n", mark, p)
			}
			fmt.Fprintf(e.Out, "  %s %s\n", s.Dim.Render("never captured:"), strings.Join(d.Exclude, " "))
			fmt.Fprintf(e.Out, "  install\n")
			for _, m := range d.Install {
				av := s.Dim.Render("needs " + m.Needs)
				if m.Available {
					av = s.Accent.Render("ready")
				}
				fmt.Fprintf(e.Out, "    %-5s %s  %s\n", m.ID, m.Command, av)
			}
			return nil
		},
	}
}

type installPlan struct {
	Harness   string              `json:"harness"`
	Method    string              `json:"method,omitempty"`
	Command   string              `json:"command,omitempty"`
	Methods   []installMethodInfo `json:"methods"`
	Installed bool                `json:"installed"` // binary already on PATH
	Executed  bool                `json:"executed"`
	DryRun    bool                `json:"dry_run,omitempty"`
}

func harnessInstallCmd(e *Env) *cobra.Command {
	var method string
	var yes, dry, force bool
	cmd := &cobra.Command{
		Use:   "install <harness>",
		Short: "Print (or, with --yes, run) the official install command of a harness",
		Long: "Prints the documented install command of the harness. Nothing is executed without --yes,\n" +
			"and --dry-run never executes. Commands run as your user (no sudo). Several are `curl | sh`\n" +
			"scripts from the vendor: read them first. The default method is the first one whose tool\n" +
			"(npm, brew, curl, python) is on PATH.",
		Example: "  agentic harness install codex\n  agentic harness install gemini-cli --method brew --yes\n" +
			"  agentic harness install aider --json",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: compHarnessNames,
		RunE: func(cmd *cobra.Command, args []string) error {
			h, err := harness.Get(args[0])
			if err != nil {
				return err
			}
			plan := installPlan{Harness: h.Name, Methods: installMethods(h), DryRun: dry}
			if plan.Methods == nil {
				return fmt.Errorf("%s has no documented install command", h.Name)
			}
			if h.Bin != "" {
				_, err := exec.LookPath(h.Bin)
				plan.Installed = err == nil
			}
			var chosen *installMethodInfo
			for i, m := range plan.Methods {
				if (method == "" && m.Available) || (method != "" && m.ID == method) {
					chosen = &plan.Methods[i]
					break
				}
			}
			if method != "" && chosen == nil {
				ids := make([]string, 0, len(plan.Methods))
				for _, m := range plan.Methods {
					ids = append(ids, m.ID)
				}
				return fmt.Errorf("%s has no install method %q (have: %s)", h.Name, method, strings.Join(ids, ", "))
			}
			if chosen != nil {
				plan.Method, plan.Command = chosen.ID, chosen.Command
			}
			run := yes && !dry && chosen != nil && (!plan.Installed || force)
			if run && !chosen.Available {
				return fmt.Errorf("method %s needs %q on PATH", chosen.ID, chosen.Needs)
			}
			if run {
				// human text goes to stderr in --json mode so stdout stays one JSON doc
				w := e.Out
				if e.JSON {
					w = e.Err
				}
				fmt.Fprintf(w, "%s %s\n", e.St.Header.Render("running:"), plan.Command)
				if err := runShell(cmd.Context(), plan.Command, w, e.Err); err != nil {
					return fmt.Errorf("install %s via %s failed: %w", h.Name, plan.Method, err)
				}
				plan.Executed = true
			}
			if e.JSON {
				return e.PrintJSON(plan)
			}
			s := e.St
			if plan.Installed {
				fmt.Fprintf(e.Out, "%s %s is already on PATH (use --force to install anyway)\n", s.Dim.Render("note:"), h.Bin)
			}
			if plan.Executed {
				fmt.Fprintf(e.Out, "%s %s; check with: agentic harness info %s\n", s.Accent.Render("done"), h.Name, h.Name)
				return nil
			}
			if chosen == nil {
				fmt.Fprintf(e.Out, "%s none of the install tools is on PATH; the documented methods are:\n", s.Danger.Render("no method available:"))
				for _, m := range plan.Methods {
					fmt.Fprintf(e.Out, "  %-5s %s  %s\n", m.ID, m.Command, s.Dim.Render("needs "+m.Needs))
				}
				return nil
			}
			fmt.Fprintf(e.Out, "%s (%s)\n  %s\n", s.Header.Render(h.Name+" install"), plan.Method, plan.Command)
			if len(plan.Methods) > 1 {
				fmt.Fprintf(e.Out, "%s", s.Dim.Render("  other methods: "))
				var o []string
				for _, m := range plan.Methods {
					if m.ID != plan.Method {
						o = append(o, m.ID)
					}
				}
				fmt.Fprintf(e.Out, "%s\n", s.Dim.Render(strings.Join(o, ", ")+" (--method)"))
			}
			switch {
			case dry:
				fmt.Fprintln(e.Out, s.Dim.Render("dry run: nothing executed"))
			case plan.Installed && !force:
			default:
				fmt.Fprintln(e.Out, s.Dim.Render("not executed: add --yes to run it"))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&method, "method", "", "install method id (default: first whose tool is on PATH)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "execute the command (default only prints it)")
	cmd.Flags().BoolVar(&dry, "dry-run", false, "print only, even with --yes")
	cmd.Flags().BoolVar(&force, "force", false, "install even if the binary is already on PATH")
	_ = cmd.RegisterFlagCompletionFunc("method", func(c *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		var out []string
		if len(args) == 1 {
			if h, err := harness.Get(args[0]); err == nil {
				for _, m := range h.Install {
					out = append(out, m.ID)
				}
			}
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}
