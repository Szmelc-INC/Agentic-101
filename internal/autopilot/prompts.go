package autopilot

import (
	"embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"
)

//go:embed prompts/*.md
var builtinPrompts embed.FS

// PromptNames are the templates; <prompt_dir>/<name>.md overrides one.
var PromptNames = []string{"worker", "trickle", RoleCurator, RoleRanker, RoleReview}

// PromptData is what a prompt template may use.
type PromptData struct {
	ID     string // task id (worker)
	Mode   string // effective mode
	Model  string
	Effort string
	Self   string // command name of this tool
	Tag    string
	U5     string // used share of the 5h window (trickle)
	Queue  string // "ID · prio · title" lines (trickle)
}

// PromptSource returns the template text and where it came from. An override
// that exists but can't be read is an error: never run a worker with other
// rules than the owner wrote.
func (c Config) PromptSource(name string) (text, from string, err error) {
	p := filepath.Join(c.PromptDir, name+".md")
	b, err := os.ReadFile(p)
	if err == nil {
		return string(b), p, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", p, err
	}
	b, err = builtinPrompts.ReadFile("prompts/" + name + ".md")
	return string(b), "built-in", err
}

// Prompt renders one template.
func (c Config) Prompt(name string, d PromptData) (string, error) {
	text, from, err := c.PromptSource(name)
	if err != nil {
		return "", err
	}
	t, err := template.New(name).Option("missingkey=error").Parse(text)
	if err != nil {
		return "", fmt.Errorf("prompt %s (%s): %w", name, from, err)
	}
	d.Self, d.Tag = c.Self, c.Tag
	var b strings.Builder
	if err := t.Execute(&b, d); err != nil {
		return "", fmt.Errorf("prompt %s (%s): %w", name, from, err)
	}
	out := strings.TrimRight(b.String(), "\n")
	if strings.TrimSpace(out) == "" {
		return "", fmt.Errorf("prompt %s (%s) is empty", name, from)
	}
	return out, nil
}
