// Command agentic is one CLI + TUI to find, run and manage agents,
// providers, sessions, profiles, snapshots and backups.
package main

import (
	"os"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/cli"
)

func main() { os.Exit(cli.Execute()) }
