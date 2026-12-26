// Package autopilot runs a pool of unattended agent workers over a task
// queue, sized by the claude-budget plan.
//
// One scheduling pass is Engine.Tick (a systemd timer calls it every minute).
// Everything outside the decision logic sits behind the contracts in this
// file, so a new task source, budget provider or process manager plugs in
// without touching the engine:
//
//	TaskSource  where tasks live          (built in: the `sz` CLI)
//	Budget      how much may run now      (built in: `claude-budget plan`)
//	Units       starts and stops workers  (built in: systemd --user)
//	Notifier    tells a human             (built in: a notify command)
//
// State is plain files in one directory (see State), readable by any tool.
package autopilot

import (
	"context"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
)

// Task is one item of the task source.
type Task struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"` // task, q (question), …
	Title    string   `json:"title"`
	Status   string   `json:"status"` // inbox, todo, doing, blocked, done, dropped; answered (q)
	Prio     string   `json:"prio"`   // P0 (first) … P3
	Tags     []string `json:"tags"`
	Deps     []string `json:"deps"`
	Assignee string   `json:"assignee"`
	Updated  string   `json:"updated"`
}

// TaskSource lists and updates tasks.
type TaskSource interface {
	// List returns every item in the source's own order (ties in the queue keep it).
	List(ctx context.Context) ([]Task, error)
	// Set applies key=value fields and appends msg to the task's log.
	Set(ctx context.Context, id string, fields []string, msg string) error
	// LastLog is the newest log line of a task ("" when unknown).
	LastLog(ctx context.Context, id string) string
}

// Budget says how many agents may run now. fresh skips caches.
type Budget interface {
	Plan(ctx context.Context, fresh bool) (plan.Result, error)
}

// Job is one worker to start.
type Job struct {
	ID     string // task id, or a Role*
	Unit   string // unit name without .service
	Slug   string // session name for the launcher
	Model  string
	Effort string
	Prompt string
}

// Units manages worker processes.
type Units interface {
	Running(ctx context.Context) []string         // active worker units (full names)
	Active(ctx context.Context, unit string) bool // any unit, also foreign long jobs
	Spawn(ctx context.Context, j Job) error
	Stop(ctx context.Context, units ...string) error
	Kick(ctx context.Context) error    // run one tick soon, without waiting
	Disable(ctx context.Context) error // stop scheduling ticks
}

// Notifier sends one message to a human. level: ok, run, warn, fail.
type Notifier interface {
	Notify(ctx context.Context, level, title string, fields ...string) error
}

// Role ids: workers that are not tied to one task.
const (
	RoleCurator = "curator" // fills an empty queue
	RoleRanker  = "ranker"  // scores the queue once per 5h window
	RoleTrickle = "trickle" // small items only, at the end of a 5h window
	RoleReview  = "review"  // once a day: audit recent work, plan the next 7 days, fill the queue
)

// IsRole reports whether id is a Role* and not a task id.
func IsRole(id string) bool {
	return id == RoleCurator || id == RoleRanker || id == RoleTrickle || id == RoleReview
}
