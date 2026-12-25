package cli

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/source"
)

func planCmd(e *env) *cobra.Command {
	var (
		asJSON, legacyBudget bool
		c                    = plan.Defaults()
	)
	cmd := &cobra.Command{
		Use:   "plan",
		Short: "How many agents at which effort to run now (tier, agent cap, effort shift)",
		Long: "Sizes agents and effort so the 7d allowance lands at ~100% by its reset\n" +
			"without hitting the 5h limit mid-task.\n\n" +
			"  P  = (1-u7) / (ratio*T7/5)       7d pressure (T7 = hours to the 7d reset)\n" +
			"  I  = P / duty                    intensity\n" +
			"  N7 = clamp(ceil(I*nmax), 1, nmax)\n" +
			"  N5 = floor((pause5-u5) / (b5*min(check,t5)))   t5 = minutes to the 5h reset\n" +
			"  agents = min(N7, N5); 0 at u5>=spawn5; PAUSE at u5>=pause5; LEAN at u7>=stop7\n\n" +
			"Tiers by I: >=1 MAX (effort +1), >=0.6 HIGH, >=0.3 NORMAL, else SLOW (effort -1).\n" +
			"Non-live data (snapshots, or the probe failed): at most 1 agent, tier <= NORMAL.\n\n" +
			"Constants: flag > env (BP_RATIO BP_DUTY BP_NMAX BP_B5 BP_CHECK BP_SPAWN5 BP_PAUSE5\n" +
			"BP_STOP7; BP_CACHE_S for the probe cache) > config \"plan\" > built-in default.",
		Example: "  claude-budget plan\n  claude-budget plan --json | jq .agents\n  claude-budget plan --source snapshots --nmax 4",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			k, err := planConsts(e, cmd, c)
			if err != nil {
				return err
			}
			if legacyBudget {
				e.src = source.Snapshots
			}
			now := time.Now()
			r, err := e.source().Read(context.Background(), now, e.fresh)
			if err != nil {
				return err
			}
			res := plan.Plan(r, now, k)
			if asJSON {
				return printJSONLine(res)
			}
			fmt.Println(res.Line())
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&asJSON, "json", false, "print the plan as one JSON object")
	f.BoolVar(&legacyBudget, "budget", false, "same as --source snapshots (prototype compatibility)")
	_ = f.MarkHidden("budget")
	f.Float64Var(&c.Ratio, "ratio", c.Ratio, "share of 7d one full 5h window costs")
	f.Float64Var(&c.Duty, "duty", c.Duty, "share of remaining hours with sessions running")
	f.IntVar(&c.NMax, "nmax", c.NMax, "agent ceiling")
	f.Float64Var(&c.B5, "b5", c.B5, "5h burn per agent per minute (fraction)")
	f.Float64Var(&c.Check, "check", c.Check, "minutes between agent checkpoints")
	f.Float64Var(&c.Spawn5, "spawn5", c.Spawn5, "u5 at/above which no new agents start")
	f.Float64Var(&c.Pause5, "pause5", c.Pause5, "u5 at/above which everything pauses")
	f.Float64Var(&c.Stop7, "stop7", c.Stop7, "u7 at/above which to run lean")
	return cmd
}

// planConsts merges config < env < flags.
func planConsts(e *env, cmd *cobra.Command, flags plan.Consts) (plan.Consts, error) {
	p := e.cfg.Plan
	k := plan.Consts{Ratio: p.Ratio, Duty: p.Duty, NMax: p.NMax, B5: p.B5, Check: p.Check,
		Spawn5: p.Spawn5, Pause5: p.Pause5, Stop7: p.Stop7}
	k, err := k.EnvOverride(os.Getenv)
	if err != nil {
		return k, err
	}
	set := map[string]func(){
		"ratio": func() { k.Ratio = flags.Ratio }, "duty": func() { k.Duty = flags.Duty },
		"nmax": func() { k.NMax = flags.NMax }, "b5": func() { k.B5 = flags.B5 },
		"check": func() { k.Check = flags.Check }, "spawn5": func() { k.Spawn5 = flags.Spawn5 },
		"pause5": func() { k.Pause5 = flags.Pause5 }, "stop7": func() { k.Stop7 = flags.Stop7 },
	}
	for name, apply := range set {
		if cmd.Flags().Changed(name) {
			apply()
		}
	}
	switch {
	case k.Ratio <= 0 || k.Duty <= 0:
		return k, fmt.Errorf("ratio and duty must be > 0")
	case k.NMax < 1:
		return k, fmt.Errorf("nmax must be >= 1")
	case k.B5 <= 0:
		return k, fmt.Errorf("b5 must be > 0")
	}
	return k, nil
}
