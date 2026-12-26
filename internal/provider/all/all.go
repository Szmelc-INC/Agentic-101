// Package all links every built-in provider into the binary. A new provider
// package adds one blank import here.
package all

import (
	_ "github.com/Szmelc-INC/Agentic-101/internal/provider/claude"
	_ "github.com/Szmelc-INC/Agentic-101/internal/provider/gemini"
	_ "github.com/Szmelc-INC/Agentic-101/internal/provider/groq"
	_ "github.com/Szmelc-INC/Agentic-101/internal/provider/ollama"
	_ "github.com/Szmelc-INC/Agentic-101/internal/provider/openrouter"
	_ "github.com/Szmelc-INC/Agentic-101/internal/provider/zai"
)
