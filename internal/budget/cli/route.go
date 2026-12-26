package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/route"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/source"
)

// routeOut is the JSON form: the budget state, then one hint (JOB given) or
// every job's hint (routes).
type routeOut struct {
	Level    string `json:"level"`
	Tier     string `json:"tier"`
	Agents   int    `json:"agents"`
	Eco      string `json:"eco"`
	EcoWhy   string `json:"eco_reason"`
	Keeps    string `json:"keeps"`
	ResumeAt string `json:"resume_at,omitempty"`
	Src      string `json:"src"`
	*route.Hint
	Routes []route.Hint `json:"routes,omitempty"`
}

func routeCmd(e *env) *cobra.Command {
	var (
		asJSON bool
		items  int
	)
	cmd := &cobra.Command{
		Use:   "route [JOB]",
		Short: "Who does a job now: Claude, a szr route, WRAPI, or wait",
		Long: "Maps the budget (plan tier + eco-hint) to who does a kind of job, per\n" +
			"ROUTING.md §3. The level comes first:\n\n" +
			"  full    plan MAX/HIGH, eco-hint OK   Claude keeps design, code, review, small parts\n" +
			"  normal  plan NORMAL, eco-hint OK     Claude keeps design, decisions, code that matters\n" +
			"  lean    plan SLOW or eco-hint LEAN   Claude keeps decisions and final review only\n" +
			"  finish  plan LEAN (u7 >= stop7)      Claude finishes lean, no new agents\n" +
			"  pause   plan PAUSE (u5 >= pause5)    wait for the 5h reset; local private/bulk run on\n\n" +
			"Jobs: " + strings.Join(route.Names(), ", ") + " (aliases: summarise, draft,\n" +
			"review, second-opinion, …). With JOB it prints one line whose first word is the\n" +
			"target: a szr route (private, bulk, long, reason, quick), claude, wrapi or wait;\n" +
			"then the command to run and why. Without JOB it prints the whole table.\n" +
			"private always stays on the machine (szr private). --items N sizes bulk and\n" +
			"quick jobs: at full, up to 50 items stay with Claude.\n\n" +
			"Tier and agents are the same as `claude-budget plan` (BP_* env, config \"plan\").",
		Example: "  claude-budget route\n  claude-budget route bulk --items 300\n" +
			"  [ \"$(claude-budget route summarise | cut -d' ' -f1)\" = claude ] || echo hand off\n" +
			"  claude-budget route long --json | jq -r .cmd",
		Args: cobra.MaximumNArgs(1),
		ValidArgsFunction: func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return route.Names(), cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			job := ""
			if len(args) == 1 {
				j, err := route.Resolve(args[0])
				if err != nil {
					return err
				}
				job = j
			}
			if items < 0 {
				return fmt.Errorf("--items must be >= 0")
			}
			k, err := planConsts(e, cmd, plan.Defaults())
			if err != nil {
				return err
			}
			out, err := e.route(time.Now(), k, job, items)
			if err != nil {
				return err
			}
			if asJSON {
				return printJSONLine(out)
			}
			fmt.Print(routeText(out))
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&asJSON, "json", false, "print as one JSON object")
	f.IntVar(&items, "items", 0, "job size in items (0 = small or unknown)")
	return cmd
}

// route reads the budget once (live source, else snapshots) and decides job
// ("" = every job).
func (e *env) route(now time.Time, k plan.Consts, job string, items int) (routeOut, error) {
	st, _, r, err := e.statusReading(now)
	if err != nil {
		return routeOut{}, err
	}
	var res plan.Result
	if r != nil {
		res = plan.Plan(*r, now, k)
	} else {
		snaps := &source.SnapshotSource{Path: e.cfg.Snapshots, Params: e.cfg.Params()}
		pr, err := snaps.Read(context.Background(), now, false)
		if err != nil {
			// No data at all: a hint is still useful, so assume what plan
			// assumes for non-live data (tier <= NORMAL, 1 agent).
			res = plan.Result{Tier: "UNKNOWN", Agents: 1, Src: "no data (" + err.Error() + "): assuming normal"}
		} else {
			res = plan.Plan(pr, now, k)
		}
	}
	eco := "OK"
	switch {
	case !st.HaveData:
		eco = "UNKNOWN"
	case st.Lean:
		eco = "LEAN"
	}
	level := route.LevelOf(res.Tier, st.HaveData && st.Lean)
	out := routeOut{Level: level, Tier: res.Tier, Agents: res.Agents, Eco: eco, EcoWhy: st.Reason,
		Keeps: route.Keeps(level), Src: res.Src}
	if level == route.Pause {
		out.ResumeAt = res.ResumeAt
	}
	resume := func(h route.Hint) route.Hint {
		if h.Runner == route.Wait {
			h.Why += " at " + res.ResumeAt
		}
		return h
	}
	if job != "" {
		h := resume(route.Decide(level, job, items))
		out.Hint = &h
		return out, nil
	}
	for _, h := range route.Table(level, items) {
		out.Routes = append(out.Routes, resume(h))
	}
	return out, nil
}

// routeText is one line for a job; for the table, a header and one row per job.
func routeText(o routeOut) string {
	if o.Hint != nil {
		return o.Hint.Line() + "\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s · plan %s agents<=%d · eco %s: %s · %s\n%s\n", o.Level, o.Tier, o.Agents, o.Eco, o.EcoWhy, o.Src, o.Keeps)
	for _, h := range o.Routes {
		detail := h.Cmd
		if detail == "" {
			detail = h.Why
		}
		fmt.Fprintf(&b, "  %-8s %-8s %s\n", h.Job, h.Target(), detail)
	}
	return b.String()
}
