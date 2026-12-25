package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	"github.com/Szmelc-INC/Agentic-101/internal/provider"
	"github.com/Szmelc-INC/Agentic-101/internal/session"
)

func init() { Register(10, statusCmd) }

type statusOpts struct {
	providers []string
	sessions  int
}

func statusCmd(e *Env) *cobra.Command {
	var o statusOpts
	cmd := &cobra.Command{
		Use:   "status",
		Short: "One screen: budget, providers, sessions",
		Long: "Probes every registered provider (claude: the claude-budget chain, free when the\n" +
			"usage endpoint answers) and lists the session boards under <root>/.sessions.",
		Example: "  agentic status\n  agentic status --json | jq '.providers[0].extra.agents'\n  agentic status --root ~/code/x -n 3",
		Args:    cobra.NoArgs,
		RunE:    func(*cobra.Command, []string) error { return runStatus(e, o) },
	}
	cmd.Flags().StringSliceVarP(&o.providers, "provider", "p", nil, "only these providers (default: all)")
	cmd.Flags().IntVarP(&o.sessions, "sessions", "n", 5, "max sessions to list (0 = all)")
	_ = cmd.RegisterFlagCompletionFunc("provider", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return provider.Names(), cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}

func runStatus(e *Env, o statusOpts) error {
	r := state.Gather(context.Background(), state.Options{Root: e.ProjectRoot(), Providers: o.providers, Sessions: o.sessions})
	if e.JSON {
		return e.PrintJSON(r)
	}
	fmt.Fprint(e.Out, RenderStatus(e, r))
	return nil
}

// RenderStatus is the text form of a Report (also used by tests).
func RenderStatus(e *Env, r state.Report) string {
	s := e.St
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n\n", s.Title.Render("agentic"), s.Dim.Render(r.Root))
	b.WriteString(s.Header.Render("Providers") + "\n")
	for _, p := range r.Providers {
		fmt.Fprintf(&b, "  %-10s %s", p.Provider, stateBadge(e, p.State))
		if p.Source != "" {
			fmt.Fprintf(&b, "  %s", s.Dim.Render("source "+p.Source))
		}
		b.WriteString("\n")
		for _, w := range p.Windows {
			if w.Used < 0 {
				note := "not measured"
				if w.Note != "" {
					note += ", " + w.Note
				}
				fmt.Fprintf(&b, "           %-6s %s\n", w.Name, s.Dim.Render(note))
				continue
			}
			fmt.Fprintf(&b, "           %-6s %s %s  %s\n", w.Name, s.Gauge(w.Used*100, -1, 20), s.Pct(w.Used*100, 101),
				s.Dim.Render(resetText(w.ResetAt, r.At)))
		}
		if p.Summary != "" {
			fmt.Fprintf(&b, "           %s\n", s.Silver.Render(p.Summary))
		}
		if p.Err != "" && p.Err != p.Summary {
			fmt.Fprintf(&b, "           %s\n", s.Danger.Render(trunc(p.Err, 160)))
		}
	}
	fmt.Fprintf(&b, "\n%s %s\n", s.Header.Render("Sessions"), s.Dim.Render(fmt.Sprintf("(%d)", len(r.Sessions))))
	if len(r.Sessions) == 0 {
		b.WriteString(s.Dim.Render("  none under "+r.Root+"/"+session.Dir) + "\n")
	} else {
		rows := make([][]string, 0, len(r.Sessions))
		for _, ss := range r.Sessions {
			c := ss.Counts
			rows = append(rows, []string{ss.ID, sessionState(e, ss.State), itoa(c[session.Todo]), itoa(c[session.Doing]),
				itoa(c[session.Blocked]), itoa(c[session.Done]), ago(ss.Modified, r.At)})
		}
		tbl := s.Table([]string{"ID", "STATE", "TODO", "DOING", "BLOCK", "DONE", "UPDATED"}, rows,
			map[int]bool{2: true, 3: true, 4: true, 5: true})
		for _, line := range strings.Split(strings.TrimRight(tbl, "\n"), "\n") {
			b.WriteString("  " + line + "\n")
		}
	}
	for _, msg := range r.Errors {
		b.WriteString(s.Danger.Render(msg) + "\n")
	}
	return b.String()
}

func stateBadge(e *Env, st string) string {
	switch st {
	case provider.StateOK:
		return e.St.Accent.Bold(true).Render(st)
	case provider.StateLimited, provider.StateDown:
		return e.St.Danger.Bold(true).Render(st)
	}
	return e.St.Silver.Render(st)
}

func sessionState(e *Env, st string) string {
	switch st {
	case session.Doing:
		return e.St.Accent.Bold(true).Render(st)
	case session.Blocked:
		return e.St.Danger.Render(st)
	case session.Done, "empty":
		return e.St.Dim.Render(st)
	}
	return e.St.Silver.Render(st)
}

func resetText(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := t.Sub(now).Round(time.Minute)
	return fmt.Sprintf("reset %s (in %s)", t.Local().Format("Mon 15:04"), dur(d))
}

func ago(t, now time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return dur(now.Sub(t).Round(time.Minute)) + " ago"
}

func dur(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	switch {
	case h >= 48:
		return fmt.Sprintf("%dd%dh", h/24, h%24)
	case h > 0:
		return fmt.Sprintf("%dh%02dm", h, m)
	}
	return fmt.Sprintf("%dm", m)
}

func itoa(n int) string {
	if n == 0 {
		return "-"
	}
	return fmt.Sprint(n)
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
