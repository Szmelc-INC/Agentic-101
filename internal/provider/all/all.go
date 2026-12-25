// Package all links every built-in provider into the binary. A new provider
// package adds one blank import here.
package all

import (
	_ "github.com/Szmelc-INC/Agentic-101/internal/provider/claude"
)
