package autopilot

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
)

// Engine makes the scheduling decisions; all effects go through the contracts.
type Engine struct {
	Cfg    Config
	St     State
	Tasks  TaskSource
	Budget Budget
	Units  Units
	Notify Notifier
	Env    func(string) string // AP_MODE and AP_MAX beat the state files
}

func (e *Engine) getenv(k string) string {
	if e.Env == nil {
		return ""
	}
	return e.Env(k)
}

// Mode is the configured mode: $AP_MODE, state file, config.
func (e *Engine) Mode() string {
	for _, m := range []string{e.getenv("AP_MODE"), e.St.Get("mode")} {
		if ValidMode(m) {
			return m
		}
	}
	return e.Cfg.Mode
}

// MaxWorkers is the worker cap: $AP_MAX, state file, config.
func (e *Engine) MaxWorkers() int {
	var n int
	if _, err := fmt.Sscanf(e.getenv("AP_MAX"), "%d", &n); err == nil && n >= 0 {
		return n
	}
	return int(e.St.Int("max", int64(e.Cfg.MaxWorkers)))
}

// notify tells the human. A chat outage must not stop the scheduler, but it
// must not go unnoticed either: failures land in the log.
func (e *Engine) notify(ctx context.Context, level, title string, fields ...string) {
	if err := e.Notify.Notify(ctx, level, title, fields...); err != nil {
		e.St.Log("notify FAILED (%s): %v", title, err)
	}
}

func unitOf(id string) string { return "ap-" + strings.ToLower(id) }

// idOf is the inverse of unitOf for a full unit name.
func idOf(unit string) string {
	id := strings.TrimSuffix(strings.TrimPrefix(unit, "ap-"), ".service")
	if IsRole(id) {
		return id
	}
	return strings.ToUpper(id)
}

func (e *Engine) alive(ctx context.Context, id string) bool {
	return e.Units.Active(ctx, unitOf(id)+".service")
}

// tricklePhase: past the spawn stop, every regular worker gone, not switched off.
func (e *Engine) tricklePhase(p plan.Result, running []string) bool {
	return p.U5 >= e.Cfg.Limits.Spawn5 && !e.St.Has("trickle-off") &&
		!slices.ContainsFunc(running, func(u string) bool { return idOf(u) != RoleTrickle })
}

// guard enforces the hold and kill limits; true = workers may spawn.
func (e *Engine) guard(ctx context.Context, p plan.Result, running []string) bool {
	l := e.Cfg.Limits
	hold5, kill5 := l.Hold5, l.Kill5
	trickle := e.tricklePhase(p, running)
	if trickle {
		hold5, kill5 = l.TrickleHold5, l.TrickleKill5
	}
	u5, u7 := num(p.U5), num(p.U7)
	held := e.St.Has("hold")
	switch {
	case p.U5 >= kill5 || p.U7 >= l.Kill7:
		_ = e.St.Touch("hold")
		if len(running) > 0 {
			e.St.Log("KILL u5=%s u7=%s: stopping %d workers", u5, u7, len(running))
			if err := e.Units.Stop(ctx, running...); err != nil {
				e.St.Log("KILL failed: %v", err)
			}
		}
		return false
	case p.U5 >= hold5 || p.U7 >= l.Hold7:
		if !held {
			_ = e.St.Touch("hold")
			e.St.Log("HOLD u5=%s u7=%s: workers checkpoint and exit", u5, u7)
		}
		return false
	case !held:
		return true
	case trickle:
		_ = e.St.Remove("hold")
		e.St.Log("TRICKLE u5=%s: regular workers gone, hold lifted", u5)
		return true
	case p.U5 >= l.ResumeBelow5:
		return false // still the same 5h window: wait for the reset
	}
	_ = e.St.Remove("hold", "trickle-off")
	e.St.Log("RESUME u5=%s u7=%s (5h reset)", u5, u7)
	e.notify(ctx, "run", "autopilot resumed after 5h reset", "u7|"+u7)
	return true
}

// rankGate runs the ranker first in every new 5h window and keeps the other
// workers waiting until it ended (at most rank_wait_min); true = go on.
func (e *Engine) rankGate(ctx context.Context, p plan.Result) bool {
	now := e.St.Now()
	started := func(def int64) time.Duration {
		return now.Sub(time.Unix(e.St.Int("runs/ranker.start", def), 0))
	}
	if e.alive(ctx, RoleRanker) {
		if started(now.Unix()) < time.Duration(e.Cfg.Limits.RankWaitMin)*time.Minute {
			e.St.Log("rank gate: ranker running, workers wait")
			return false
		}
		return true
	}
	const none = 0 // the 5h window opens with the first request
	reset := now.Unix() + int64(p.M5)*60
	if p.U5 <= 0 && p.M5 >= 299 {
		reset = none
	}
	last := e.St.Int("rank.for", 0)
	if e.St.Get("rank.for") == "pending" { // it ran before its window opened: adopt that window
		if reset != none {
			_ = e.St.Put("rank.for", reset)
			return true
		}
		if started(0) < 20*time.Minute {
			return true
		}
	} else if d := reset - last; reset != none && last != 0 && max(d, -d) <= 1800 {
		return true // already ranked
	}
	if p.U5 >= e.Cfg.Limits.Spawn5 {
		return true // window mostly used: rank after the next reset
	}
	label := "not started"
	if reset == none {
		_ = e.St.Put("rank.for", "pending")
	} else {
		_ = e.St.Put("rank.for", reset)
		label = time.Unix(reset, 0).Format("15:04")
	}
	e.St.Log("rank gate: new 5h window (reset %s) → ranker first", label)
	e.spawnRole(ctx, RoleRanker)
	return false
}

// spawnRole starts the curator or the ranker (configured mode, not the live one).
func (e *Engine) spawnRole(ctx context.Context, role string) bool {
	mode, effort, model := e.Mode(), "medium", e.Cfg.Models.High
	if mode == "ECO" {
		effort = "low"
	}
	if role == RoleRanker || mode == "ECO" {
		model = e.Cfg.Models.Normal
	}
	return e.spawn(ctx, role, role, PromptData{Mode: mode, Model: model, Effort: effort})
}

func (e *Engine) spawn(ctx context.Context, id, prompt string, d PromptData) bool {
	d.ID = id
	text, err := e.Cfg.Prompt(prompt, d)
	if err == nil {
		err = e.Units.Spawn(ctx, Job{ID: id, Unit: unitOf(id), Slug: unitOf(id), Model: d.Model, Effort: d.Effort, Prompt: text})
	}
	if err != nil {
		e.St.Log("spawn FAILED %s: %v", id, err)
		return false
	}
	_ = e.St.Put("runs/"+id+".start", e.St.Now().Unix())
	_ = e.St.Put("runs/"+id+".eff", d.Effort)
	e.St.Log("spawn %s model=%s effort=%s", id, d.Model, d.Effort)
	return true
}

// waiting reports whether a task is parked on a job unit that still runs.
func (e *Engine) waiting(ctx context.Context, id string) bool {
	f := "runs/" + id + ".wait"
	u := e.St.Get(f)
	if u == "" {
		return false
	}
	if e.Units.Active(ctx, u) {
		return true
	}
	_ = e.St.Remove(f)
	e.St.Log("job %s of %s finished → resumable", u, id)
	return false
}

func (e *Engine) plan(ctx context.Context, fresh bool) (plan.Result, error) {
	p, err := e.Budget.Plan(ctx, fresh)
	if err != nil && fresh {
		p, err = e.Budget.Plan(ctx, false)
	}
	return p, err
}

// Tick is one scheduling pass. A tick that is already running makes this one
// a no-op.
func (e *Engine) Tick(ctx context.Context) error {
	if err := e.St.Init(); err != nil {
		return err
	}
	release, ok, err := e.St.lock("lock", false)
	if err != nil || !ok {
		return err
	}
	defer release()
	now := e.St.Now()
	if until := e.St.Int("until", 0); until > 0 && now.Unix() >= until {
		e.St.Log("until reached → disabling timer")
		err := e.Units.Disable(ctx)
		e.notify(ctx, "ok", "autopilot off: 7d window done", "log|"+e.St.LogPath())
		return err
	}
	if e.St.Has("stopped") {
		return nil
	}
	p, err := e.plan(ctx, true)
	if err != nil {
		e.St.Log("plan failed")
		return nil // the next tick tries again
	}
	tasks, err := e.Tasks.List(ctx)
	if err != nil {
		e.St.Log("task list failed: %v", err) // the guard below must still run
	}
	if e.unblockAnswered(ctx, tasks) {
		tasks, err = e.Tasks.List(ctx)
	}
	agents := p.Agents
	if !strings.HasPrefix(p.Src, "live") {
		agents = min(agents, 1)
	}
	running := e.Units.Running(ctx)
	e.Regulate(ctx, p, len(running), false) // may change the cap and mode read below
	if !e.guard(ctx, p, running) || !e.rankGate(ctx, p) {
		return nil
	}
	mode, live := e.Mode(), e.Cfg.liveMode(e.Mode(), p)
	head := fmt.Sprintf("mode=%s→%s budget=%s", mode, live, p.Tier)
	usage := fmt.Sprintf("u5=%s u7=%s running=%d", num(p.U5), num(p.U7), len(running))
	stamp := now.Format(time.DateTime)
	effort := effortFor(live, p.Tier)

	if p.U5 >= e.Cfg.Limits.Spawn5 { // no regular spawns; trickle once they are all gone
		phase := "drain"
		if e.tricklePhase(p, running) {
			phase = "trickle"
		}
		_ = e.St.Put("last-tick", fmt.Sprintf("%s %s %s phase=%s", stamp, head, usage, phase))
		if phase == "trickle" && len(running) == 0 && err == nil {
			e.trickle(ctx, p, live, effort, tasks)
		}
		return nil
	}

	// Daily review: its own slot, so a full pool can't starve it; the guard above still applies.
	if every := time.Duration(e.Cfg.Limits.ReviewEveryS) * time.Second; every > 0 && err == nil &&
		!e.alive(ctx, RoleReview) && now.Sub(e.St.ModTime("review.last")) > every {
		_ = e.St.Touch("review.last")
		e.spawnRole(ctx, RoleReview)
	}
	slots := min(agents, e.MaxWorkers()) - len(running)
	line := fmt.Sprintf("%s agents=%d %s slots=%d", head, agents, usage, slots)
	_ = e.St.Put("last-tick", stamp+" "+line)
	if slots <= 0 || err != nil {
		return nil
	}
	e.St.Log("tick %s", line)
	for _, t := range e.Cfg.Rank(tasks, e.St.scores(), false) {
		if slots <= 0 {
			break
		}
		if e.alive(ctx, t.ID) || e.waiting(ctx, t.ID) {
			continue
		}
		if e.St.Int("runs/"+t.ID, 0) >= int64(e.Cfg.Limits.MaxAttempts) {
			_ = e.Tasks.Set(ctx, t.ID, []string{"status=blocked"},
				fmt.Sprintf("autopilot: %d runs without finishing, needs a look", e.Cfg.Limits.MaxAttempts))
			continue
		}
		eff := effort
		if o := e.St.Get("runs/" + t.ID + ".effort"); o != "" {
			eff = o // escalation wins
		}
		_ = e.Tasks.Set(ctx, t.ID, []string{"status=doing", "assignee=" + e.Cfg.Assignee},
			fmt.Sprintf("autopilot claim (%s/%s)", live, eff))
		e.spawn(ctx, t.ID, "worker", PromptData{Mode: live, Model: e.Cfg.modelFor(live, eff), Effort: eff})
		slots--
	}
	// Free slots left = nothing spawnable → let the curator fill the queue.
	every := time.Duration(e.Cfg.Limits.CuratorEveryS) * time.Second
	if slots > 0 && !e.alive(ctx, RoleCurator) && now.Sub(e.St.ModTime("curator.last")) > every {
		_ = e.St.Touch("curator.last")
		e.spawnRole(ctx, RoleCurator)
	}
	return nil
}

func (e *Engine) unblockAnswered(ctx context.Context, tasks []Task) bool {
	changed := false
	for _, u := range e.Cfg.answered(tasks) {
		qs := strings.Join(u.questions, " ")
		if e.Tasks.Set(ctx, u.id, []string{"status=todo", "deps=" + strings.Join(u.deps, ",")},
			"autopilot: unblocked, "+qs+" answered (read the answer first: sz show)") == nil {
			e.St.Log("unblock %s (%s answered)", u.id, qs)
			changed = true
		}
	}
	return changed
}

// trickle starts one worker that finishes one small item of the queue.
func (e *Engine) trickle(ctx context.Context, p plan.Result, mode, effort string, tasks []Task) {
	ready := map[string]bool{}
	for _, t := range e.Cfg.Rank(tasks, e.St.scores(), false) {
		ready[t.ID] = !e.waiting(ctx, t.ID)
	}
	var lines []string
	for _, t := range tasks {
		if ready[t.ID] && len(lines) < 25 {
			lines = append(lines, fmt.Sprintf("%s · %s · %s", t.ID, t.Prio, t.Title))
		}
	}
	if len(lines) == 0 {
		e.St.Log("trickle: queue empty")
		return
	}
	e.St.Log("trickle u5=%s mode=%s → one atomic item", num(p.U5), mode)
	e.spawn(ctx, RoleTrickle, RoleTrickle, PromptData{Mode: mode, Model: e.Cfg.modelFor(mode, effort), Effort: effort,
		U5: num(p.U5), Queue: strings.Join(lines, "\n")})
}

// Ended records the end of a worker run (systemd ExecStopPost). Two runs in a
// row that fail within 5 minutes stop the autopilot; a run during a budget
// hold does not count as an attempt.
func (e *Engine) Ended(ctx context.Context, id, result string) error {
	if err := e.St.Init(); err != nil {
		return err
	}
	now := e.St.Now().Unix()
	d := now - e.St.Int("runs/"+id+".start", now)
	switch {
	case e.St.Has("hold"):
		e.St.Log("ended %s after %d min (budget hold, not counted)", id, d/60)
		return nil
	case d < 300 && result != "" && result != "success":
		n := e.St.Int("fastfail", 0) + 1
		_ = e.St.Put("fastfail", n)
		e.St.Log("ended %s after %ds (fast failure %d)", id, d, n)
		if n >= 2 {
			_ = e.St.Touch("stopped")
			e.St.Log("2 fast failures → stopped")
			e.notify(ctx, "fail", "autopilot stopped: workers die in <5 min", "last|"+id, "logs|journalctl --user -u 'ap-*'")
			return nil
		}
	default:
		_ = e.St.Put("fastfail", 0)
		_ = e.St.Put("runs/"+id, e.St.Int("runs/"+id, 0)+1)
		e.St.Log("ended %s after %d min", id, d/60)
	}
	return e.Units.Kick(ctx)
}
