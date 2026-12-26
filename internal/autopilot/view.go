package autopilot

import (
	"context"
	"strings"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
)

// Worker is one running worker.
type Worker struct {
	ID      string `json:"id"`
	Unit    string `json:"unit"`
	Minutes int    `json:"minutes"`
	Run     int64  `json:"run"` // 1 = first run of this task
	Effort  string `json:"effort"`
	Title   string `json:"title,omitempty"`
	LastLog string `json:"last_log,omitempty"`
}

// Queued is one queue row.
type Queued struct {
	Item
	WaitsFor string `json:"waits_for,omitempty"` // unit the task is parked on
}

// View is everything `status` and the TUI tab show.
type View struct {
	At       time.Time    `json:"at"`
	State    string       `json:"state"` // on, paused, hold, drain, trickle
	Mode     string       `json:"mode"`
	Live     string       `json:"live_mode"`
	Model    string       `json:"model"`
	Effort   string       `json:"effort"`
	Max      int          `json:"max_workers"`
	Timer    bool         `json:"timer"`
	Trickle  bool         `json:"trickle"`
	Until    *time.Time   `json:"until,omitempty"`
	Plan     *plan.Result `json:"plan,omitempty"`
	LastTick string       `json:"last_tick"`
	Workers  []Worker     `json:"workers"`
	Queue    []Queued     `json:"queue"`
	Log      []string     `json:"log"`
	Errors   []string     `json:"errors,omitempty"`
}

// Look gathers a View without changing anything.
func (e *Engine) Look(ctx context.Context, logLines int) View {
	now := e.St.Now()
	v := View{At: now, State: "on", Mode: e.Mode(), Max: e.MaxWorkers(), Trickle: !e.St.Has("trickle-off"),
		Timer: e.Units.Active(ctx, e.Cfg.Timer), LastTick: e.St.Get("last-tick"), Log: e.St.Tail(logLines),
		Workers: []Worker{}, Queue: []Queued{}}
	if u := e.St.Int("until", 0); u > 0 {
		t := time.Unix(u, 0)
		v.Until = &t
	}
	running := e.Units.Running(ctx)
	if p, err := e.plan(ctx, false); err != nil {
		v.Errors = append(v.Errors, "budget: "+err.Error())
	} else {
		v.Plan = &p
		v.Live = e.Cfg.liveMode(v.Mode, p)
		v.Effort = effortFor(v.Live, p.Tier)
		v.Model = e.Cfg.modelFor(v.Live, v.Effort)
		if p.U5 >= e.Cfg.Limits.Spawn5 {
			v.State = "drain"
			if e.tricklePhase(p, running) {
				v.State = "trickle"
			}
		}
	}
	if e.St.Has("hold") {
		v.State = "hold"
	}
	if e.St.Has("stopped") {
		v.State = "paused"
	}
	tasks, err := e.Tasks.List(ctx)
	if err != nil {
		v.Errors = append(v.Errors, "tasks: "+err.Error())
	}
	title := map[string]string{}
	for _, t := range tasks {
		title[t.ID] = t.Title
	}
	busy := map[string]bool{}
	for _, w := range e.workers(running) {
		w.Title = title[w.ID]
		if !IsRole(w.ID) {
			w.LastLog = strings.TrimSpace(e.Tasks.LastLog(ctx, w.ID))
		}
		busy[w.ID] = true
		v.Workers = append(v.Workers, w)
	}
	for _, it := range e.Cfg.Rank(tasks, e.St.scores(), false) {
		if !busy[it.ID] {
			v.Queue = append(v.Queue, Queued{Item: it, WaitsFor: e.St.Get("runs/" + it.ID + ".wait")})
		}
	}
	return v
}

// Workers lists the running workers, without titles and log lines.
func (e *Engine) Workers(ctx context.Context) []Worker { return e.workers(e.Units.Running(ctx)) }

func (e *Engine) workers(running []string) []Worker {
	now := e.St.Now().Unix()
	var out []Worker
	for _, u := range running {
		id := idOf(u)
		out = append(out, Worker{ID: id, Unit: u, Run: e.St.Int("runs/"+id, 0) + 1, Effort: e.St.Get("runs/" + id + ".eff"),
			Minutes: int(now-e.St.Int("runs/"+id+".start", now)) / 60})
	}
	return out
}
