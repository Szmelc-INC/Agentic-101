package cli

import (
	"github.com/spf13/cobra"

	budgetcli "github.com/Szmelc-INC/Agentic-101/internal/budget/cli"
	centralacli "github.com/Szmelc-INC/Agentic-101/internal/centrala/cli"
)

// The standalone binaries claude-budget and centrala are also subcommands:
// the same command tree under another name.
func init() {
	Register(15, func(*Env) *cobra.Command {
		return mount(budgetcli.NewRoot(), "budget", "Claude usage windows, pace and agent plan (= claude-budget)")
	})
	Register(77, func(e *Env) *cobra.Command {
		c := mount(centralacli.NewRoot(e.Out, e.Err), "centrala [flags] [MISSION...] [-- CLAUDE-ARGS...]",
			"Central Claude Code sessions, one workspace per mission (= centrala)")
		c.Aliases = []string{"hq"}
		return c
	})
}

// mount turns a root command into a subcommand. Its own completion command
// goes away: `agentic completion` covers the whole tree.
func mount(c *cobra.Command, use, short string) *cobra.Command {
	c.Use, c.Short, c.Version = use, short, ""
	for _, s := range c.Commands() {
		if s.Name() == "completion" {
			c.RemoveCommand(s)
		}
	}
	return c
}
