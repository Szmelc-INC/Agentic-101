// Package plan sizes agents and effort so the 7d allowance lands at ~100% by
// its reset without hitting the 5h limit mid-task.
//
// Formula (all fractions 0..1):
//
//	R  = 1 - u7                      unspent weekly allowance
//	P  = R / (Ratio * T7 / 5)        7d pressure; Ratio = share of 7d one full 5h
//	                                 window costs (~0.20) => full throttle burns
//	                                 100% in 25 h. P>=1: even full throttle
//	                                 cannot spend it all.
//	I  = P / Duty                    intensity; Duty = share of remaining hours
//	                                 with sessions actually running (0.5)
//	N7 = clamp(ceil(I * NMax), 1, NMax)
//	N5 = floor((Pause5 - u5) / (B5 * min(Check, t5)))  agents the 5h window
//	                                 carries until the next checkpoint (B5 = 5h
//	                                 burn per agent per minute; horizon >= 1 min)
//	N  = min(N7, N5); u5 >= Spawn5 -> 0 new; u5 >= Pause5 -> PAUSE;
//	u7 >= Stop7 -> LEAN.
//
// Tiers by I: >=1 MAX (effort +1), >=0.6 HIGH, >=0.3 NORMAL, else SLOW
// (effort -1). Non-live data (probe failed): max 1 agent, tier <= NORMAL.
package plan

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
)

// Consts tune the plan.
type Consts struct {
	Ratio  float64
	Duty   float64
	NMax   int
	B5     float64
	Check  float64
	Spawn5 float64
	Pause5 float64
	Stop7  float64
}

// Defaults are the measured constants.
func Defaults() Consts {
	return Consts{Ratio: 0.20, Duty: 0.5, NMax: 8, B5: 0.0043, Check: 15, Spawn5: 0.80, Pause5: 0.89, Stop7: 0.90}
}

// EnvOverride applies BP_RATIO BP_DUTY BP_NMAX BP_B5 BP_CHECK (and
// BP_SPAWN5 BP_PAUSE5 BP_STOP7). Unparsable values are reported.
func (c Consts) EnvOverride(getenv func(string) string) (Consts, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	fl := map[string]*float64{"BP_RATIO": &c.Ratio, "BP_DUTY": &c.Duty, "BP_B5": &c.B5, "BP_CHECK": &c.Check,
		"BP_SPAWN5": &c.Spawn5, "BP_PAUSE5": &c.Pause5, "BP_STOP7": &c.Stop7}
	for k, p := range fl {
		if v := getenv(k); v != "" {
			f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil {
				return c, fmt.Errorf("%s=%q: %w", k, v, err)
			}
			*p = f
		}
	}
	if v := getenv("BP_NMAX"); v != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return c, fmt.Errorf("BP_NMAX=%q: %w", v, err)
		}
		c.NMax = n
	}
	return c, nil
}

// Result is the plan. Field order and JSON keys match the prototype.
type Result struct {
	Tier        string  `json:"tier"`
	Agents      int     `json:"agents"`
	EffortShift int     `json:"effort_shift"`
	P           float64 `json:"P"`
	I           float64 `json:"I"`
	U5          float64 `json:"u5"`
	U7          float64 `json:"u7"`
	H7          float64 `json:"h_to_7d_reset"`
	M5          int     `json:"min_to_5h_reset"`
	ResumeAt    string  `json:"resume_at"`
	Src         string  `json:"src"`
}

var shifts = map[string]int{"MAX": 1, "HIGH": 0, "NORMAL": 0, "SLOW": -1, "LEAN": -1, "PAUSE": -1}

// Plan computes the plan for reading r at now.
func Plan(r calc.Reading, now time.Time, c Consts) Result {
	u5, u7 := r.U5, r.U7
	t7 := math.Max(r.R7.Sub(now).Hours(), 0.1)
	t5 := math.Max(r.R5.Sub(now).Minutes(), 0)
	p := (1 - u7) / (c.Ratio * t7 / 5)
	i := p / c.Duty
	n7 := max(1, min(c.NMax, int(math.Ceil(i*float64(c.NMax)))))
	n5 := max(0, int(math.Floor((c.Pause5-u5)/(c.B5*math.Max(1, math.Min(c.Check, t5))))))
	n := min(n7, n5)
	tier := "SLOW"
	switch {
	case i >= 1:
		tier = "MAX"
	case i >= 0.6:
		tier = "HIGH"
	case i >= 0.3:
		tier = "NORMAL"
	}
	src := r.Src
	if !r.Live() {
		n = min(n, 1)
		if tier == "MAX" || tier == "HIGH" {
			tier = "NORMAL"
		}
		src += " FALLBACK: capped to 1 agent, snapshots undercount"
	}
	if u7 >= c.Stop7 {
		tier, n = "LEAN", 0
	}
	if u5 >= c.Spawn5 {
		n = 0
	}
	if u5 >= c.Pause5 {
		tier = "PAUSE"
	}
	return Result{Tier: tier, Agents: n, EffortShift: shifts[tier], P: round(p, 2), I: round(i, 2),
		U5: u5, U7: u7, H7: round(t7, 1), M5: int(math.RoundToEven(t5)),
		ResumeAt: r.R5.Add(time.Minute).Local().Format("15:04"), Src: src}
}

// round mirrors Python's round(x, n) (half to even).
func round(x float64, n int) float64 {
	p := math.Pow(10, float64(n))
	return math.RoundToEven(x*p) / p
}

// pyFloat prints a float like Python's str(): shortest repr, always a dot.
func pyFloat(v float64) string {
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}

// Line is the one-line text form (same format as the prototype).
func (r Result) Line() string {
	return fmt.Sprintf("%s agents<=%d effort%+d · I=%s P=%s · 5h %.0f%% (reset %dm, resume %s) · 7d %.0f%% (reset %sh) · %s",
		r.Tier, r.Agents, r.EffortShift, pyFloat(r.I), pyFloat(r.P), r.U5*100, r.M5, r.ResumeAt,
		r.U7*100, pyFloat(r.H7), r.Src)
}
