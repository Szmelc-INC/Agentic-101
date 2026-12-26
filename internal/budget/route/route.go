// Package route turns the budget state into a hand-off decision: for a kind of
// job, who does it right now. The answer is Claude itself, a szmelc-router
// route (run through the `szr` wrapper), WRAPI, or nobody until the 5h reset.
// It has only pure functions.
//
// The policy is ROUTING.md §3 (compute/ROUTING.md in Sernik's ~/.important):
//
//	level   when                              Claude keeps
//	full    plan MAX or HIGH, eco-hint OK     design, code, review, small mechanical parts
//	normal  plan NORMAL, eco-hint OK          design, decisions, code that matters
//	lean    plan SLOW, or eco-hint LEAN       only decisions and final review
//	finish  plan LEAN (u7 >= stop7)           finishes lean, no new agents
//	pause   plan PAUSE (u5 >= pause5)         nothing: checkpoint, resume after the reset
//
// eco-hint UNKNOWN (no data) does not downgrade the level, because non-live
// data already caps the plan tier at NORMAL. Private data goes to the local
// `private` route at every level and never to Claude or WRAPI.
package route

import (
	"fmt"
	"strings"
)

// Levels, from the most Claude work to the least.
const (
	Full   = "full"
	Normal = "normal"
	Lean   = "lean"
	Finish = "finish"
	Pause  = "pause"
)

// Runners.
const (
	Claude = "claude"
	Szr    = "szr"
	Wrapi  = "wrapi"
	Wait   = "wait"
)

// BulkInline is the job size (items) up to which Claude does bulk and quick
// jobs itself at the full level. Above it they go to the router.
const BulkInline = 50

// ManyItems is the job size above which a note says to pack many items into
// one call (or use `army plan`) instead of looping over `szr exec`.
const ManyItems = 1000

// Job is a kind of work (ROUTING.md §2).
type Job struct {
	Name string `json:"name"`
	Desc string `json:"desc"`
}

// Jobs lists the job kinds in table order.
var Jobs = []Job{
	{"private", "private data (chats, logs near secrets)"},
	{"bulk", "bulk / mechanical: extract, classify, rewrite, summarise"},
	{"long", "long context (>=100K tokens): dumps, big logs"},
	{"reason", "second opinion, hard reasoning"},
	{"quick", "fast small calls: labels, yes/no, routing"},
	{"web", "web-grounded answers, big fan-out"},
	{"code", "writing code and docs (at lean: first drafts)"},
	{"decide", "design, decisions, final review"},
}

var aliases = map[string]string{
	"secret": "private", "secrets": "private",
	"mechanical": "bulk", "extract": "bulk", "classify": "bulk", "rewrite": "bulk",
	"summarise": "bulk", "summarize": "bulk", "summary": "bulk",
	"context": "long", "dump": "long",
	"second-opinion": "reason", "opinion": "reason", "reasoning": "reason",
	"label": "quick", "small": "quick", "fast": "quick",
	"search": "web", "research": "web",
	"draft": "code", "docs": "code", "doc": "code",
	"design": "decide", "decision": "decide", "review": "decide",
}

// Names returns the job names in table order.
func Names() []string {
	out := make([]string, len(Jobs))
	for i, j := range Jobs {
		out[i] = j.Name
	}
	return out
}

// Resolve maps a job name or alias (any case) to its job name.
func Resolve(name string) (string, error) {
	n := strings.ToLower(strings.TrimSpace(name))
	if a, ok := aliases[n]; ok {
		return a, nil
	}
	for _, j := range Jobs {
		if j.Name == n {
			return n, nil
		}
	}
	return "", fmt.Errorf("unknown job %q (jobs: %s)", name, strings.Join(Names(), ", "))
}

// LevelOf picks the policy row from the plan tier and the eco-hint verdict.
// An unknown tier counts as NORMAL.
func LevelOf(tier string, ecoLean bool) string {
	switch tier {
	case "PAUSE":
		return Pause
	case "LEAN":
		return Finish
	}
	switch {
	case ecoLean || tier == "SLOW":
		return Lean
	case tier == "MAX" || tier == "HIGH":
		return Full
	}
	return Normal
}

// Keeps says what Claude keeps at a level and what goes out (ROUTING.md §3).
func Keeps(level string) string {
	switch level {
	case Full:
		return "Claude keeps design, code, review and small mechanical parts; the router takes bulk jobs over ~50 items and long-context reads"
	case Lean:
		return "Claude keeps only decisions and final review; everything mechanical goes out, first drafts of docs and code included, and Claude checks it"
	case Finish:
		return "7d nearly spent: Claude finishes lean with no new agents; everything else goes to the router"
	case Pause:
		return "5h window nearly full: checkpoint and resume after the reset; only local private and bulk jobs keep running"
	}
	return "Claude keeps design, decisions and code that matters; the router takes all bulk and summarising work and second opinions"
}

// Commands for each szr route (ROUTING.md §2) and for WRAPI.
var cmds = map[string]string{
	"private": `szr exec -m private -q -f FILE "…"`,
	"bulk":    `szr exec -m bulk -q -f FILE "…"`,
	"long":    `szr exec -m long -q --timeout 60 --deadline 10m -f FILE "…"`,
	"reason":  `szr exec -m reason -q "…"`,
	"quick":   `szr exec -m quick -q "…"`,
	Wrapi:     "wrapi_ask / wrapi_batch (load the delegate skill first)",
}

// Hint is the decision for one job.
type Hint struct {
	Job    string `json:"job"`
	Runner string `json:"runner"`          // claude | szr | wrapi | wait
	Route  string `json:"route,omitempty"` // szr route when Runner is szr
	Cmd    string `json:"cmd,omitempty"`
	Why    string `json:"why"`
}

// Target is the hint in one word: the szr route name, or the runner.
func (h Hint) Target() string {
	if h.Runner == Szr {
		return h.Route
	}
	return h.Runner
}

// Line is the one-line text form: target first, so `cut -d' ' -f1` works.
func (h Hint) Line() string {
	s := h.Target()
	if h.Cmd != "" {
		s += " · " + h.Cmd
	}
	return s + " · " + h.Why
}

func szr(job, route, why string) Hint {
	return Hint{Job: job, Runner: Szr, Route: route, Cmd: cmds[route], Why: why}
}

func claude(job, why string) Hint { return Hint{Job: job, Runner: Claude, Why: why} }

// Decide says who does job (a name from Jobs) at level. items is the job size
// (0 = small or unknown); it matters for bulk and quick at the full level.
func Decide(level, job string, items int) Hint {
	if level == Pause {
		switch job {
		case "private":
			return szr(job, "private", "pause: local only, may run unattended; Claude checks it after the reset")
		case "bulk":
			return szr(job, "bulk", "pause: may run unattended; Claude checks it after the reset")
		}
		return Hint{Job: job, Runner: Wait, Why: "pause: checkpoint, resume after the 5h reset"}
	}
	h := decide(level, job, items)
	if h.Runner == Szr && items > ManyItems {
		h.Why += "; thousands of items: pack many into one call, or use `army plan`"
	}
	return h
}

func decide(level, job string, items int) Hint {
	big := items > BulkInline
	switch job {
	case "private":
		return szr(job, "private", "private data never leaves the machine: local chain, no cloud fallback")
	case "bulk":
		if level == Full && !big {
			return claude(job, fmt.Sprintf("full: small mechanical parts inline when faster; over ~%d items use szr bulk", BulkInline))
		}
		if level == Full {
			return szr(job, "bulk", fmt.Sprintf("full: over ~%d items, bulk work goes to the router", BulkInline))
		}
		return szr(job, "bulk", level+": bulk and mechanical work goes to the router")
	case "long":
		return szr(job, "long", level+": long-context reads go to the router")
	case "reason":
		if level == Full {
			return claude(job, "full: Claude reviews, e.g. an Opus review subagent")
		}
		return szr(job, "reason", level+": second opinions go to the router")
	case "quick":
		if level == Full && !big {
			return claude(job, fmt.Sprintf("full: small calls inline; over ~%d items use szr quick", BulkInline))
		}
		if level == Full {
			return szr(job, "quick", fmt.Sprintf("full: over ~%d items, small calls go to the router", BulkInline))
		}
		return szr(job, "quick", level+": small mechanical calls go to the router")
	case "web":
		return Hint{Job: job, Runner: Wrapi, Cmd: cmds[Wrapi], Why: level + ": web-grounded answers and big fan-outs go to WRAPI"}
	case "code":
		switch level {
		case Full, Normal:
			return claude(job, level+": Claude writes code that matters")
		}
		return szr(job, "reason", level+": the router drafts it (or WRAPI); Claude reviews the output")
	case "decide":
		if level == Finish {
			return claude(job, "finish: Claude decides and reviews, lean, no new agents")
		}
		return claude(job, level+": design, decisions and final review stay with Claude")
	}
	return Hint{Job: job, Runner: Claude, Why: "unknown job: Claude decides"}
}

// Table decides every job at level, in table order.
func Table(level string, items int) []Hint {
	out := make([]Hint, len(Jobs))
	for i, j := range Jobs {
		out[i] = Decide(level, j.Name, items)
	}
	return out
}
