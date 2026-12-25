// Command centrala launches central Claude Code sessions (alias hq).
package main

import (
	"os"

	"github.com/Szmelc-INC/Agentic-101/internal/centrala/cli"
)

func main() { os.Exit(cli.Execute()) }
