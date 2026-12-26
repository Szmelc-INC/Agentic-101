package autopilot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
)

// HookPre is the PreToolUse hook of a worker: during a budget hold only
// checkpoint commands pass. It returns the refusal text ("" = allowed).
// Input it can't parse is refused during a hold. This keeps a well-meaning
// worker inside the budget; it is not a security boundary.
func (e *Engine) HookPre(worker string, in io.Reader) string {
	if worker == "" || !e.St.Has("hold") {
		return ""
	}
	var call struct {
		Tool  string `json:"tool_name"`
		Input struct {
			Command string `json:"command"`
		} `json:"tool_input"`
	}
	if err := json.NewDecoder(in).Decode(&call); err == nil && call.Tool == "Bash" && e.holdAllowed().MatchString(call.Input.Command) {
		return ""
	}
	return fmt.Sprintf("BUDGET HOLD: 5h/7d limit almost used. Checkpoint now (git commit+push WIP, sz log %s \"HOLD checkpoint → next step\"), "+
		"then end your answer. Only %s commands are allowed.", worker, strings.Join(e.allowed(), "/"))
}

func (e *Engine) allowed() []string {
	out := append([]string(nil), e.Cfg.HoldAllow...)
	if !slices.Contains(out, e.Cfg.Self) {
		out = append(out, e.Cfg.Self)
	}
	return out
}

func (e *Engine) holdAllowed() *regexp.Regexp {
	var alt []string
	for _, a := range e.allowed() {
		alt = append(alt, strings.Join(strings.Fields(regexp.QuoteMeta(a)), `[ \t]+`))
	}
	return regexp.MustCompile(`(?m)^[ \t]*(cd [^;|&\n]*&&[ \t]*)?(` + strings.Join(alt, "|") + `)(\s|$)`)
}

// HookEvent handles every other hook of a worker (Stop): log and kick a tick.
func (e *Engine) HookEvent(ctx context.Context, worker, event string) error {
	if worker == "" {
		return nil
	}
	e.St.Log("hook %s %s", event, worker)
	return e.Units.Kick(ctx)
}
