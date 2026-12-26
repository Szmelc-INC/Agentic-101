package autopilot

import (
	"slices"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
)

// Modes set the base model and effort of every worker:
//
//	ECO     low effort, eco model
//	NORMAL  medium, normal model
//	HIGH    high, high model
//	MAX     the budget tier decides the effort, high model
//	AUTO    follows the budget tier: MAX/HIGH → HIGH, NORMAL → NORMAL, else ECO
//
// From limits.spawn5 on, every mode drops to NORMAL, from limits.eco5 to ECO.
var Modes = []string{"AUTO", "ECO", "NORMAL", "HIGH", "MAX"}

// Efforts a worker may ask for with `escalate`.
var Efforts = []string{"low", "medium", "high", "xhigh"}

// ValidMode reports whether m is one of Modes.
func ValidMode(m string) bool { return slices.Contains(Modes, m) }

// liveMode is the mode in effect right now.
func (c Config) liveMode(mode string, p plan.Result) string {
	if p.U5 >= c.Limits.Spawn5 {
		if mode == "ECO" || p.U5 >= c.Limits.Eco5 {
			return "ECO"
		}
		return "NORMAL"
	}
	if mode != "AUTO" {
		return mode
	}
	switch p.Tier {
	case "MAX", "HIGH":
		return "HIGH"
	case "NORMAL":
		return "NORMAL"
	}
	return "ECO"
}

// modelFor picks the model; high and xhigh effort always get the high model.
func (c Config) modelFor(mode, effort string) string {
	switch {
	case effort == "high" || effort == "xhigh":
		return c.Models.High
	case mode == "ECO":
		return c.Models.Eco
	case mode == "NORMAL":
		return c.Models.Normal
	}
	return c.Models.High
}

// effortFor is the base effort of a mode.
func effortFor(mode, tier string) string {
	switch mode {
	case "ECO":
		return "low"
	case "NORMAL":
		return "medium"
	case "HIGH":
		return "high"
	}
	switch tier {
	case "MAX", "HIGH":
		return "high"
	case "NORMAL":
		return "medium"
	}
	return "low"
}
