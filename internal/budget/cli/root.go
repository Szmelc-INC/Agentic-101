// Package cli wires the cobra command tree.
package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/muesli/termenv"
	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/config"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/snap"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/ui"
)

// Version is set by -ldflags "-X .../cli.Version=...".
var Version = "dev"

type env struct {
	cfgPath string
	file    string
	noColor bool
	cfg     config.Config
	st      ui.Styles
}

func (e *env) load() error {
	c, err := config.Load(e.cfgPath)
	if err != nil {
		return err
	}
	if e.file != "" {
		c.Snapshots = e.file
	}
	if e.noColor || !ui.ColorWanted() {
		ui.DisableColor()
	}
	e.cfg, e.st = c, ui.New(c.Colors)
	return nil
}

// status loads the last 8 days of snapshots and computes the status now.
func (e *env) status(now time.Time) (calc.Status, []snap.Snapshot, error) {
	snaps, err := snap.Load(e.cfg.Snapshots, now.Add(-8*24*time.Hour).Unix())
	if err != nil {
		return calc.Status{}, nil, err
	}
	return calc.Compute(snaps, now, e.cfg.Params()), snaps, nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// Execute runs the CLI.
func Execute() int {
	e := &env{}
	root := &cobra.Command{
		Use:   "claude-budget",
		Short: "Track Claude Code 5h/7d usage limits and pace the weekly budget",
		Long: "szmelc-budget reads usage snapshots recorded by the Claude Code statusline hook\n" +
			"and tells you how fast the 5-hour and 7-day limits burn, where the weekly one\n" +
			"lands at reset, and how much you may spend per day to never get locked out.",
		SilenceUsage:      true,
		SilenceErrors:     true,
		Version:           Version,
		PersistentPreRunE: func(*cobra.Command, []string) error { return e.load() },
	}
	pf := root.PersistentFlags()
	pf.StringVar(&e.cfgPath, "config", "", "config file (default "+config.Path()+")")
	pf.StringVar(&e.file, "file", "", "snapshots file (default from config)")
	pf.BoolVar(&e.noColor, "no-color", false, "disable colors (also NO_COLOR)")

	root.AddCommand(nowCmd(e), historyCmd(e), watchCmd(e), ecoCmd(e), tuiCmd(e), pruneCmd(e), configCmd(e))
	styleHelp(root)

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "claude-budget:", err)
		return 1
	}
	return 0
}

// styleHelp colors cobra's help/usage output per command.
func styleHelp(root *cobra.Command) {
	paint := func(code string) func(string) string {
		return func(s string) string {
			if !ui.ColorWanted() || hasFlag("--no-color") || termenv.NewOutput(os.Stdout).Profile == termenv.Ascii {
				return s
			}
			return "\x1b[" + code + "m" + s + "\x1b[0m"
		}
	}
	cobra.AddTemplateFunc("hdr", paint("1;38;2;31;138;138"))
	cobra.AddTemplateFunc("cmd", paint("38;2;192;192;192"))
	cobra.AddTemplateFunc("dim", paint("38;2;108;108;108"))
	root.SetUsageTemplate(`{{hdr "Usage:"}}{{if .Runnable}}
  {{cmd .UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{cmd .CommandPath}} [command]{{end}}{{if gt (len .Aliases) 0}}

{{hdr "Aliases:"}}
  {{.NameAndAliases}}{{end}}{{if .HasExample}}

{{hdr "Examples:"}}
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}

{{hdr "Commands:"}}{{range .Commands}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{cmd (rpad .Name .NamePadding)}} {{dim .Short}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

{{hdr "Flags:"}}
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

{{hdr "Global Flags:"}}
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableSubCommands}}

{{dim (printf "Use \"%s [command] --help\" for more information about a command." .CommandPath)}}{{end}}
`)
}

func hasFlag(name string) bool {
	for _, a := range os.Args[1:] {
		if a == name || strings.HasPrefix(a, name+"=") {
			return true
		}
	}
	return false
}
