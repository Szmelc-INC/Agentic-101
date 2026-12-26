package autopilot

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
)

// Regulator (Sernik 2026-12-26): pace the pool so the 7d window is used up by its reset without
// running the 5h window dry hours before its own reset. Every RegulateEveryS it measures the 5h
// burn rate since its last sample, projects u5 at the 5h reset and moves one step on Ladder
// (worker cap + mode) towards the landing target:
//
//	target = min(Land5, u5 + need7 · min(t5, t7)),  need7 = (1 − u7) / ratio / t7   [5h share per hour]
//	proj   = u5 + rate · t5
//
// |target − proj| ≤ Band5 holds; under → one level up, over → one level down (two when the
// projection crosses Hold5 with over an hour left). Running workers are never stopped: the hold and
// kill limits stay the guard. A new 5h window restarts at level 1; more than two direction reversals
// in one window freeze the level until the next window.

// Level is one step of the ladder.
type Level struct {
	Max  int
	Mode string
}

// Ladder from slowest to fastest. Level 1 is the default (1 worker, NORMAL).
var Ladder = []Level{{0, "NORMAL"}, {1, "NORMAL"}, {1, "HIGH"}, {2, "HIGH"}, {3, "HIGH"}, {4, "HIGH"}}

// RegSample is one budget reading.
type RegSample struct {
	At int64   `json:"at"`
	U5 float64 `json:"u5"`
	U7 float64 `json:"u7"`
	H7 float64 `json:"h7"`
	M5 int     `json:"m5"`
}

// RegState is what the regulator remembers between runs (state file regulate.json).
type RegState struct {
	Level     int       `json:"level"`
	Window    int64     `json:"window"` // 5h reset epoch (10 min buckets) of Last
	Last      RegSample `json:"last"`
	LastDir   int       `json:"last_dir"`
	Reversals int       `json:"reversals"`
}

// RegDecision is one regulation step, for the log and --dry-run.
type RegDecision struct {
	From, To   int
	Rate, Proj float64 // 5h share per hour; projected u5 at the 5h reset
	Target     float64
	Why        string
	Measured   bool
}

func (d RegDecision) String() string {
	return fmt.Sprintf("L%d→L%d (%s) rate=%.3f/h proj=%.2f target=%.2f: %s",
		d.From, d.To, levelName(d.To), d.Rate, d.Proj, d.Target, d.Why)
}

func levelName(i int) string { return fmt.Sprintf("%d×%s", Ladder[i].Max, Ladder[i].Mode) }

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

func window(s RegSample) int64 { return (s.At + int64(s.M5)*60 + 300) / 600 * 600 }

// ratioAt is the 7d share of one full 5h window at now.
func (c Config) ratioAt(now time.Time) float64 {
	for _, kv := range c.BudgetEnv(now) {
		if v, ok := strings.CutPrefix(kv, "BP_RATIO="); ok {
			var f float64
			if _, err := fmt.Sscanf(v, "%g", &f); err == nil && f > 0 {
				return f
			}
		}
	}
	return 0.2 // claude-budget default: one 5h window ≈ 20% of 7d
}

// regulateStep is the pure decision: state + new sample → new state.
func (c Config) regulateStep(st RegState, s RegSample, running int, ratio float64) (RegState, RegDecision) {
	l := c.Limits
	st.Level = max(0, min(st.Level, len(Ladder)-1))
	d := RegDecision{From: st.Level, To: st.Level}
	win := window(s)
	if st.Last.At == 0 || abs64(win-st.Window) > 1800 || s.U5+0.02 < st.Last.U5 {
		d.To, d.Why = 1, "new 5h window → default level"
		return RegState{Level: 1, Window: win, Last: s}, d
	}
	dt := float64(s.At-st.Last.At) / 3600
	if dt < 0.2 {
		d.Why = "too soon after the last sample"
		return st, d
	}
	t5, t7 := float64(s.M5)/60, math.Max(s.H7, 0.1)
	d.Measured = true
	d.Rate = math.Max(0, s.U5-st.Last.U5) / dt
	d.Proj = s.U5 + d.Rate*t5
	d.Target = math.Min(l.Land5, s.U5+(1-s.U7)/ratio/t7*math.Min(t5, t7))
	st.Last = s
	gap := d.Target - d.Proj
	dir := 0
	switch {
	case s.U5 >= l.Spawn5:
		d.Why = "past the spawn stop: drain/trickle decide"
	case st.Reversals > 2:
		d.Why = "frozen: too many reversals in this window"
	case gap > l.Band5 && st.Level == len(Ladder)-1:
		d.Why = "under target, ladder at its top"
	case gap > l.Band5 && running < Ladder[st.Level].Max:
		d.Why = "under target, but fewer workers run than allowed (queue or budget starved)"
	case gap > l.Band5:
		dir, d.Why = 1, "under target"
	case gap < -l.Band5:
		dir, d.Why = -1, "over target"
		if d.Proj >= l.Hold5 && t5 > 1 {
			dir, d.Why = -2, "would hit the hold limit before the reset"
		}
	default:
		d.Why = "in band"
	}
	if dir != 0 {
		sign := 1
		if dir < 0 {
			sign = -1
		}
		if st.LastDir != 0 && sign != st.LastDir {
			st.Reversals++
		}
		st.LastDir = sign
		st.Level = max(0, min(st.Level+dir, len(Ladder)-1))
	}
	d.To = st.Level
	return st, d
}

// Regulate runs one regulation step if it is due (force: now). It writes the worker cap and the
// mode state files that tick reads.
func (e *Engine) Regulate(ctx context.Context, p plan.Result, running int, force bool) (RegDecision, bool) {
	every := time.Duration(e.Cfg.Limits.RegulateEveryS) * time.Second
	now := e.St.Now()
	if !force && (every <= 0 || now.Sub(e.St.ModTime("regulate.json")) < every) {
		return RegDecision{}, false
	}
	var st RegState
	_ = json.Unmarshal([]byte(e.St.Get("regulate.json")), &st)
	if !strings.HasPrefix(p.Src, "live") {
		e.St.Log("regulate: budget source %q is not live → keep L%d", p.Src, st.Level)
		_ = e.St.Touch("regulate.json")
		return RegDecision{From: st.Level, To: st.Level, Why: "stale sensor"}, true
	}
	s := RegSample{At: now.Unix(), U5: p.U5, U7: p.U7, H7: p.H7, M5: p.M5}
	st, d := e.Cfg.regulateStep(st, s, running, e.Cfg.ratioAt(now))
	b, _ := json.Marshal(st)
	_ = e.St.Put("regulate.json", string(b))
	lv := Ladder[d.To]
	if e.MaxWorkers() != lv.Max {
		_ = e.St.Put("max", lv.Max)
	}
	if e.Mode() != lv.Mode {
		_ = e.St.Put("mode", lv.Mode)
	}
	e.St.Log("regulate u5=%s u7=%s running=%d %s", num(p.U5), num(p.U7), running, d)
	return d, true
}

// RegulateNow runs one regulation step at once (fresh budget reading).
func (e *Engine) RegulateNow(ctx context.Context) (RegDecision, error) {
	if err := e.St.Init(); err != nil {
		return RegDecision{}, err
	}
	p, err := e.plan(ctx, true)
	if err != nil {
		return RegDecision{}, err
	}
	d, _ := e.Regulate(ctx, p, len(e.Units.Running(ctx)), true)
	return d, nil
}
