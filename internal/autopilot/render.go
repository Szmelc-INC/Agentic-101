package autopilot

import (
	"fmt"
	"strings"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/ui"
)

// RenderBudget is the header: state, mode, both windows, last tick.
func RenderBudget(s ui.Styles, c Config, v View) string {
	var b strings.Builder
	state := s.Accent.Render(v.State)
	if v.State == "paused" || v.State == "hold" {
		state = s.Danger.Render(v.State)
	}
	fmt.Fprintf(&b, "%s %s  mode %s", s.Title.Render("autopilot"), state, s.Bold.Render(v.Mode))
	if v.Plan != nil {
		fmt.Fprintf(&b, " → %s (%s, %s)  budget %s", v.Live, v.Model, v.Effort, v.Plan.Tier)
	}
	fmt.Fprintf(&b, "  workers %d/%d", len(v.Workers), v.Max)
	if !v.Timer {
		b.WriteString("  " + s.Danger.Render("timer off"))
	}
	b.WriteString("\n")
	if p := v.Plan; p != nil {
		l := c.Limits
		row := func(name string, used, line float64, reset, marks string) {
			fmt.Fprintf(&b, "  %s %s %s  %s\n", name, s.Gauge(used*100, line*100, 24), s.Pct(used*100, line*100), s.Dim.Render("reset in "+reset+" · "+marks))
		}
		pc := func(f float64) string { return num(float64(int(f*1000+0.5))/10) + "%" }
		row("5h", p.U5, l.Spawn5, fmt.Sprintf("%dh%02dm", p.M5/60, p.M5%60),
			"spawn stop "+pc(l.Spawn5)+", hold "+pc(l.Hold5)+", kill "+pc(l.Kill5))
		row("7d", p.U7, l.Hold7, num(p.H7)+"h", "hold "+pc(l.Hold7)+", kill "+pc(l.Kill7))
	}
	extra := "trickle on"
	if !v.Trickle {
		extra = "trickle off"
	}
	if v.Until != nil {
		extra += " · until " + v.Until.Format("2006-01-02 15:04")
	}
	if v.LastTick != "" {
		extra += " · last tick " + v.LastTick
	}
	b.WriteString("  " + s.Dim.Render(extra) + "\n")
	for _, e := range v.Errors {
		b.WriteString("  " + s.Danger.Render(e) + "\n")
	}
	return b.String()
}

// RenderWorker is one worker as a row plus its last log line.
func RenderWorker(s ui.Styles, w Worker) string {
	min := fmt.Sprintf("%3d min", w.Minutes)
	if w.Minutes >= 60 {
		min = s.Danger.Render(min)
	}
	out := fmt.Sprintf("%s  %s  run %d  %-6s  %s", s.Accent.Render(fmt.Sprintf("%-7s", w.ID)), min, w.Run, w.Effort, w.Title)
	if w.LastLog != "" {
		out += "\n    " + s.Dim.Render(w.LastLog)
	}
	return out
}

// RenderQueued is one queue row.
func RenderQueued(s ui.Styles, q Queued) string {
	title := q.Title
	if q.WaitsFor != "" { // first, so a narrow terminal does not cut it off
		title = s.Silver.Render("waits for "+q.WaitsFor) + "  " + title
	}
	return fmt.Sprintf("%s  %-2s  %5s  %s", s.Accent.Render(fmt.Sprintf("%-7s", q.ID)), q.Prio, num(q.Rank), title)
}

// RenderLog colors one event line.
func RenderLog(s ui.Styles, line string) string {
	for _, bad := range []string{" HOLD", " KILL", "FAILED", "failed", "fast failure", "stopped"} {
		if strings.Contains(line, bad) {
			return s.Danger.Render(line)
		}
	}
	if strings.Contains(line, " spawn ") {
		return s.Accent.Render(line)
	}
	return s.Dim.Render(line)
}

// Render is the text of `agentic autopilot status` with at most n queue rows.
func Render(s ui.Styles, c Config, v View, n int) string {
	var b strings.Builder
	b.WriteString(RenderBudget(s, c, v))
	b.WriteString("\n" + s.Header.Render("Workers") + "\n")
	if len(v.Workers) == 0 {
		b.WriteString(s.Dim.Render("  none running") + "\n")
	}
	for _, w := range v.Workers {
		b.WriteString("  " + RenderWorker(s, w) + "\n")
	}
	fmt.Fprintf(&b, "\n%s %s\n", s.Header.Render("Queue"), s.Dim.Render(fmt.Sprintf("(%d)", len(v.Queue))))
	if len(v.Queue) == 0 {
		b.WriteString(s.Dim.Render("  empty: the curator fills it on the next tick with a free slot") + "\n")
	}
	for i, q := range v.Queue {
		if i == n {
			b.WriteString(s.Dim.Render(fmt.Sprintf("  … %d more: agentic autopilot rank show", len(v.Queue)-n)) + "\n")
			break
		}
		b.WriteString("  " + RenderQueued(s, q) + "\n")
	}
	if len(v.Log) > 0 {
		b.WriteString("\n" + s.Header.Render("Log") + "\n")
		for _, l := range v.Log {
			b.WriteString("  " + RenderLog(s, l) + "\n")
		}
	}
	return b.String()
}
