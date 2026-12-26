// Package cli is the `agentic` command tree.
//
// Every subcommand lives in its own file and adds itself with Register from
// an init(), so parallel work on different commands never touches the same
// file. Shared state is Env.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"

	"github.com/spf13/cobra"

	bconfig "github.com/Szmelc-INC/Agentic-101/internal/budget/config"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/ui"
	"github.com/Szmelc-INC/Agentic-101/internal/centrala"
	"github.com/Szmelc-INC/Agentic-101/internal/session"

	_ "github.com/Szmelc-INC/Agentic-101/internal/provider/all" // built-in providers
)

// Version is set by -ldflags "-X .../agentic/cli.Version=...".
var Version = "dev"

// Env is shared by all commands (global flags + output).
type Env struct {
	Root    string // --root: project root (default: git toplevel of cwd)
	JSON    bool   // --json
	NoColor bool   // --no-color / NO_COLOR
	Verbose bool   // -v
	Out     io.Writer
	Err     io.Writer
	St      ui.Styles
}

// ProjectRoot resolves --root.
func (e *Env) ProjectRoot() string {
	if e.Root != "" {
		return e.Root
	}
	return session.Root(".")
}

// PrintJSON writes v indented to Out.
func (e *Env) PrintJSON(v any) error {
	enc := json.NewEncoder(e.Out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

type entry struct {
	order int
	make  func(*Env) *cobra.Command
}

var commands []entry

// Register adds a subcommand factory. order sorts help output (status 10,
// budget 15, config 20, snapshot 30, session 40, backup 50, profile 60, army 70,
// autopilot 75, centrala 77, harness 80, provider 90, zcode 95, tui 100).
func Register(order int, f func(*Env) *cobra.Command) {
	commands = append(commands, entry{order, f})
}

// DefaultCmd runs when agentic gets no subcommand; the TUI sets it to itself
// (when stdin is a TTY). nil = status.
var DefaultCmd func(e *Env, cmd *cobra.Command) error

// NewRoot builds the command tree writing to out/errw.
func NewRoot(out, errw io.Writer) *cobra.Command {
	e := &Env{Out: out, Err: errw}
	root := &cobra.Command{
		Use:   "agentic",
		Short: "Find, run and manage agents, providers, sessions and their limits",
		Long: "agentic answers: what agents and providers do I have, what state are they in,\n" +
			"what are they allowed to do, and how do I switch or restore them.\n" +
			"Every command is scriptable (--json); `agentic tui` browses the same data.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       Version,
		PersistentPreRun: func(*cobra.Command, []string) {
			if e.NoColor || !ui.ColorWanted() {
				ui.DisableColor()
			}
			e.St = ui.New(bconfig.Default().Colors)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if DefaultCmd != nil {
				return DefaultCmd(e, cmd)
			}
			return runStatus(e, statusOpts{sessions: 5})
		},
	}
	root.SetOut(out)
	root.SetErr(errw)
	pf := root.PersistentFlags()
	pf.StringVar(&e.Root, "root", "", "project root (default: git toplevel of the current dir)")
	pf.BoolVar(&e.JSON, "json", false, "print JSON instead of text")
	pf.BoolVar(&e.NoColor, "no-color", false, "disable colors (also NO_COLOR)")
	pf.BoolVarP(&e.Verbose, "verbose", "v", false, "more detail")
	sort.SliceStable(commands, func(i, j int) bool { return commands[i].order < commands[j].order })
	for _, c := range commands {
		root.AddCommand(c.make(e))
	}
	ui.StyleHelp(root)
	return root
}

// ExitError ends agentic with a specific exit code (hooks need 2 to block a
// tool call). With a nil Err nothing more is printed.
type ExitError struct {
	Code int
	Err  error
}

func (x ExitError) Error() string {
	if x.Err != nil {
		return x.Err.Error()
	}
	return fmt.Sprintf("exit %d", x.Code)
}

// Execute runs the CLI and returns the exit code.
func Execute() int {
	return ExitCode(NewRoot(os.Stdout, os.Stderr).ExecuteContext(context.Background()), os.Stderr)
}

// ExitCode prints err and maps it to an exit code.
func ExitCode(err error, w io.Writer) int {
	var x ExitError
	switch {
	case err == nil:
		return 0
	case errors.Is(err, centrala.ErrRefused): // same code as the centrala binary
		fmt.Fprintln(w, "agentic:", err)
		return 3
	case errors.As(err, &x):
		if x.Err != nil {
			fmt.Fprintln(w, "agentic:", x.Err)
		}
		return x.Code
	}
	fmt.Fprintln(w, "agentic:", err)
	return 1
}
