package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
)

// Summary renders the `claude-budget now` block (also the TUI's main panel).
func (s Styles) Summary(st calc.Status, gaugeW int) string {
	if !st.HaveData {
		return s.Danger.Render("no data") + "  " + s.Dim.Render(st.Reason)
	}
	var b strings.Builder
	label := func(t string) string { return s.Silver.Render(fmt.Sprintf("%-11s", t)) }
	when := func(t time.Time) string {
		f := "15:04"
		if t.Local().YearDay() != st.Now.Local().YearDay() {
			f = "Mon 15:04"
		}
		return t.Local().Format(f)
	}

	if st.D7ResetPassed {
		fmt.Fprintf(&b, "%s %s  %s\n", s.Highlight.Render("7d"), s.Gauge(0, -1, gaugeW),
			s.Accent.Render("reset since last sample · fresh week")+s.Dim.Render("  next reset "+when(st.D7Reset)+" (in "+calc.Dur(st.D7Reset.Sub(st.Now))+")"))
	} else {
		fmt.Fprintf(&b, "%s %s %s  %s %s\n", s.Bold.Render("7d"), s.Gauge(st.D7, st.PaceLine, gaugeW), s.Pct(st.D7, st.PaceLine+0.0001),
			s.Dim.Render("resets "+when(st.D7Reset)), s.Accent.Render("in "+calc.Dur(st.D7Reset.Sub(st.Now))))
	}
	if st.H5ResetPassed || st.H5Reset.IsZero() {
		fmt.Fprintf(&b, "%s %s %s\n", s.Bold.Render("5h"), s.Gauge(0, -1, gaugeW), s.Dim.Render("  0%  window reset, idle"))
	} else {
		fmt.Fprintf(&b, "%s %s %s  %s %s\n", s.Bold.Render("5h"), s.Gauge(st.H5, -1, gaugeW), s.Pct(st.H5, 89.999),
			s.Dim.Render("resets "+when(st.H5Reset)), s.Accent.Render("in "+calc.Dur(st.H5Reset.Sub(st.Now))))
	}
	b.WriteString("\n")

	var rates []string
	for _, r := range st.Rates {
		v := s.Dim.Render("—")
		if r.OK {
			v = fmt.Sprintf("%.2f%%/h", r.PerH)
		}
		rates = append(rates, s.Dim.Render(r.Label)+" "+v)
	}
	cyc := s.Dim.Render("—")
	if st.CycleRate > 0 {
		cyc = fmt.Sprintf("%.2f%%/h", st.CycleRate)
	}
	rates = append(rates, s.Dim.Render("week avg")+" "+cyc)
	b.WriteString(label("burn rate") + strings.Join(rates, "   ") + "\n")

	if !st.D7ResetPassed {
		proj := fmt.Sprintf("%.0f%% at reset", st.Projected)
		if st.Projected > 100 {
			proj = s.Danger.Bold(true).Render(proj)
		} else {
			proj = s.Accent.Render(proj)
		}
		line := proj + s.Dim.Render(fmt.Sprintf(" (%s, %.2f%%/h)", st.ProjSource, st.ProjRate))
		if st.RunsOut {
			line += s.Danger.Render(fmt.Sprintf(" · runs out %s, %s early", when(st.RunOutAt), calc.Dur(st.D7Reset.Sub(st.RunOutAt))))
		}
		b.WriteString(label("projection") + line + "\n")
	}
	b.WriteString(label("pace") + fmt.Sprintf("you can spend %s",
		s.Bold.Render(fmt.Sprintf("%.1f%%/day", st.PacePerDay))) +
		s.Dim.Render(fmt.Sprintf(" (%.2f%%/h) · even-pace line now %.0f%%", st.PacePerDay/24, st.PaceLine)) + "\n")

	verdict := s.Highlight.Render("OK")
	if st.Lean {
		verdict = s.DangerFill.Render("LEAN")
	}
	b.WriteString(label("verdict") + verdict + " " + st.Reason + "\n")

	age := s.Dim.Render(fmt.Sprintf("last sample %s ago", calc.Dur(st.Now.Sub(st.LastTS))))
	if st.Stale {
		age = s.Danger.Render(fmt.Sprintf("last sample %s ago (stale: Claude Code idle; claude.ai usage is not seen)", calc.Dur(st.Now.Sub(st.LastTS))))
	}
	b.WriteString(label("data") + age)
	if st.Model != "" {
		b.WriteString(s.Dim.Render(" · " + st.Model))
	}
	if st.Source != "" {
		b.WriteString(s.Dim.Render(" · source " + st.Source))
	}
	return b.String()
}

// EcoLine is the one-line hint for other tools.
func EcoLine(st calc.Status) string {
	if !st.HaveData {
		return "UNKNOWN no usage snapshots yet"
	}
	word := "OK"
	if st.Lean {
		word = "LEAN"
	}
	if st.D7ResetPassed {
		return fmt.Sprintf("%s %s · next reset in %s", word, st.Reason, calc.Dur(st.D7Reset.Sub(st.Now)))
	}
	return fmt.Sprintf("%s %s · 7d %.0f%% · spend <=%.1f%%/day · reset in %s", word, st.Reason, st.D7, st.PacePerDay, calc.Dur(st.D7Reset.Sub(st.Now)))
}
