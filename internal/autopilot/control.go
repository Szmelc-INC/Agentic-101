package autopilot

import (
	"context"
	"errors"
	"fmt"
	"os/user"
	"slices"
	"strings"
	"time"
)

// This file holds the switches a human or a worker flips; the CLI and the
// TUI both call these.

func who() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return "unknown"
}

// Pause stops new spawns; running workers finish their task.
func (e *Engine) Pause() error {
	e.St.Log("stopped by %s", who())
	return e.St.Touch("stopped")
}

// Resume undoes Pause (also the stop after 2 fast failures) and kicks a tick.
func (e *Engine) Resume(ctx context.Context) error {
	if err := e.St.Remove("stopped"); err != nil {
		return err
	}
	e.St.Log("started")
	return e.Units.Kick(ctx)
}

// SetMode stores the mode (any case).
func (e *Engine) SetMode(m string) error {
	m = strings.ToUpper(m)
	if !ValidMode(m) {
		return fmt.Errorf("mode %q: want one of %s", m, strings.Join(Modes, " "))
	}
	if err := e.St.Put("mode", m); err != nil {
		return err
	}
	e.St.Log("mode=%s by %s", m, who())
	return nil
}

// SetMax stores the worker cap.
func (e *Engine) SetMax(n int) error {
	if n < 0 {
		return errors.New("max: N must be >= 0")
	}
	if err := e.St.Put("max", n); err != nil {
		return err
	}
	e.St.Log("max=%d by %s", n, who())
	return nil
}

// SetTrickle allows or forbids the trickle phase; every 5h reset allows it again.
func (e *Engine) SetTrickle(on bool) error {
	if on {
		e.St.Log("trickle on")
		return e.St.Remove("trickle-off")
	}
	e.St.Log("trickle off")
	return e.St.Touch("trickle-off")
}

// SetUntil sets the auto-off time (zero = never).
func (e *Engine) SetUntil(t time.Time) error {
	if t.IsZero() {
		return e.St.Remove("until")
	}
	return e.St.Put("until", t.Unix())
}

// Escalate makes the next run of a task use another effort.
func (e *Engine) Escalate(id, effort, why string) error {
	if !taskID.MatchString(id) {
		return fmt.Errorf("bad task id %q (want e.g. T-0042)", id)
	}
	if !slices.Contains(Efforts, effort) {
		return fmt.Errorf("effort %q: want one of %s", effort, strings.Join(Efforts, " "))
	}
	if err := e.St.Put("runs/"+id+".effort", effort); err != nil {
		return err
	}
	e.St.Log("escalate %s → %s: %s", id, effort, why)
	return nil
}

// Park keeps a task out of the queue until unit has ended. It returns the
// full unit name.
func (e *Engine) Park(ctx context.Context, id, unit string) (string, error) {
	if !taskID.MatchString(id) {
		return "", fmt.Errorf("bad task id %q (want e.g. T-0042)", id)
	}
	if !strings.Contains(unit, ".") {
		unit += ".service"
	}
	if !e.Units.Active(ctx, unit) {
		return "", fmt.Errorf("%s is not running", unit)
	}
	if err := e.St.Put("runs/"+id+".wait", unit); err != nil {
		return "", err
	}
	e.St.Log("wait %s on %s", id, unit)
	return unit, nil
}

// StopWorker stops one running worker.
func (e *Engine) StopWorker(ctx context.Context, id string) error {
	u := unitOf(id) + ".service"
	if !e.Units.Active(ctx, u) {
		return fmt.Errorf("%s is not running", u)
	}
	if err := e.Units.Stop(ctx, u); err != nil {
		return err
	}
	e.St.Log("stopped %s by %s", u, who())
	return nil
}

// RankNow starts the ranker outside its once-per-window schedule.
func (e *Engine) RankNow(ctx context.Context) error {
	if e.alive(ctx, RoleRanker) {
		return errors.New("ranker is already running")
	}
	p, err := e.plan(ctx, false)
	if err != nil {
		return err
	}
	if p.U5 >= e.Cfg.Limits.Spawn5 {
		return fmt.Errorf("5h window at %s, spawn stop is %s: try again after the reset", num(p.U5), num(e.Cfg.Limits.Spawn5))
	}
	if !e.spawnRole(ctx, RoleRanker) {
		return errors.New("spawn failed, see " + e.St.LogPath())
	}
	return nil
}

// Queue returns the ranked queue (all: also tasks with open deps).
func (e *Engine) Queue(ctx context.Context, all bool) ([]Item, error) {
	tasks, err := e.Tasks.List(ctx)
	if err != nil {
		return nil, err
	}
	return e.Cfg.Rank(tasks, e.St.scores(), all), nil
}
