package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/army"
	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

func init() { Register(70, armyCmd) }

// armyReport is the JSON of `army status` / `army watch`.
type armyReport struct {
	At        time.Time         `json:"at"`
	Providers []provider.Status `json:"providers"`
	Queue     armyQueueCounts   `json:"queue"`
	LastError *army.LastError   `json:"last_error,omitempty"`
	LedgerErr string            `json:"ledger_error,omitempty"`
}

type armyQueueCounts struct {
	Waiting int `json:"waiting"`
	Gated   int `json:"gated"`
	Running int `json:"running"`
}

func probeTimeout() time.Duration { return 30 * time.Second }

// armyProbe probes names (all when empty), records the result in the ledger
// and builds the report.
func armyProbe(ctx context.Context, e *Env, names []string) armyReport {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout())
	defer cancel()
	sts := provider.ProbeAll(ctx, names...)
	r := armyReport{At: time.Now(), Providers: sts}
	l, err := army.Store{}.Update(sts)
	if err != nil {
		r.LedgerErr = err.Error()
	}
	if le := l.LastError(); le.Provider != "" {
		r.LastError = &le
	}
	q, _ := army.DeriveQueue(e.ProjectRoot())
	r.Queue = armyQueueCounts{len(q.Waiting), len(q.Gated), len(q.Running)}
	return r
}

func armyCmd(e *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "army",
		Short: "ARMY dashboard: provider limits, ledger, queue, health",
		Long: "ARMY is the view over every provider (Claude subscription, API providers, local\n" +
			"models): live limits, the ledger of the last known limits, the task queue and health.\n" +
			"Live probes update the ledger at $XDG_DATA_HOME/agentic/ledger.json.",
		Example: "  agentic army status\n  agentic army watch --every 2m\n  agentic army limits --json",
		Args:    cobra.NoArgs,
		RunE:    func(c *cobra.Command, _ []string) error { return c.Help() },
	}
	cmd.AddCommand(armyStatusCmd(e), armyWatchCmd(e), armyLimitsCmd(e), armyQueueCmd(e), armyHealthCmd(e))
	return cmd
}

func providerFlag(cmd *cobra.Command, dst *[]string) {
	cmd.Flags().StringSliceVarP(dst, "provider", "p", nil, "only these providers (default: all)")
	_ = cmd.RegisterFlagCompletionFunc("provider", completeProviders)
}

func completeProviders(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return provider.Names(), cobra.ShellCompDirectiveNoFileComp
}

func armyStatusCmd(e *Env) *cobra.Command {
	var names []string
	cmd := &cobra.Command{
		Use:     "status",
		Short:   "Probe every provider, update the ledger, show limits, queue, last error",
		Example: "  agentic army status\n  agentic army status -p groq,ollama --json",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			r := armyProbe(c.Context(), e, names)
			if e.JSON {
				return e.PrintJSON(r)
			}
			fmt.Fprint(e.Out, renderArmy(e, r))
			return nil
		},
	}
	providerFlag(cmd, &names)
	return cmd
}

func armyWatchCmd(e *Env) *cobra.Command {
	var names []string
	var every time.Duration
	var count int
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Re-probe on an interval and redraw (Ctrl-C exits)",
		Long: "Re-probes every --every (min 5s) and redraws; each probe updates the ledger.\n" +
			"With --json prints one JSON object per line instead of redrawing.",
		Example: "  agentic army watch --every 2m",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if every < 5*time.Second {
				every = 5 * time.Second
			}
			ctx, stop := signal.NotifyContext(c.Context(), os.Interrupt)
			defer stop()
			tty := false
			if f, ok := e.Out.(*os.File); ok {
				if fi, err := f.Stat(); err == nil {
					tty = fi.Mode()&os.ModeCharDevice != 0
				}
			}
			for n := 1; ; n++ {
				r := armyProbe(ctx, e, names)
				switch {
				case e.JSON:
					b, _ := json.Marshal(r)
					fmt.Fprintln(e.Out, string(b))
				default:
					if tty {
						fmt.Fprint(e.Out, "\033[H\033[2J")
					}
					fmt.Fprint(e.Out, renderArmy(e, r))
					fmt.Fprintf(e.Out, "%s\n", e.St.Dim.Render(fmt.Sprintf("every %s, Ctrl-C to exit", every)))
				}
				if count > 0 && n >= count {
					return nil
				}
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(every):
				}
			}
		},
	}
	providerFlag(cmd, &names)
	cmd.Flags().DurationVar(&every, "every", 60*time.Second, "probe interval")
	cmd.Flags().IntVar(&count, "count", 0, "stop after N probes (0 = until Ctrl-C)")
	_ = cmd.Flags().MarkHidden("count")
	return cmd
}

// renderArmy is the ARMY table plus the queue line.
func renderArmy(e *Env, r armyReport) string {
	s := e.St
	rows := make([][]string, 0, len(r.Providers))
	for _, p := range r.Providers {
		rows = append(rows, []string{p.Provider, nz(p.Kind), windowNames(p.Windows), windowUsed(p.Windows),
			nearestReset(p.Windows, r.At), stateBadge(e, p.State), sourceText(p)})
	}
	var b strings.Builder
	b.WriteString(s.Header.Render("ARMY") + "\n")
	tbl := s.Table([]string{"PROVIDER", "KIND", "WINDOW", "USED", "RESETS", "STATE", "SOURCE"}, rows, map[int]bool{3: true})
	b.WriteString(tbl)
	for _, p := range r.Providers {
		if p.Summary != "" && p.State != provider.StateOK {
			fmt.Fprintf(&b, "  %s %s\n", s.Dim.Render(p.Provider+":"), s.Silver.Render(p.Summary))
		}
	}
	last := "none"
	if r.LastError != nil {
		last = fmt.Sprintf("%s: %s (%s)", r.LastError.Provider, httpTrunc(r.LastError.Error, 80), ago(r.LastError.At, r.At))
	}
	fmt.Fprintf(&b, "queue: %d waiting  running: %d  last error: %s\n", r.Queue.Waiting, r.Queue.Running, last)
	if r.Queue.Gated > 0 {
		fmt.Fprintf(&b, "%s\n", s.Dim.Render(fmt.Sprintf("(%d more gated by unfinished deps)", r.Queue.Gated)))
	}
	if r.LedgerErr != "" {
		b.WriteString(s.Danger.Render("ledger: "+r.LedgerErr) + "\n")
	}
	return b.String()
}

func nz(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func httpTrunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

func windowNames(ws []provider.Window) string {
	if len(ws) == 0 {
		return "-"
	}
	n := make([]string, len(ws))
	for i, w := range ws {
		n[i] = w.Name
	}
	return strings.Join(n, " / ")
}

// windowUsed prints percentages (documented/unknown numbers as "?").
func windowUsed(ws []provider.Window) string {
	if len(ws) == 0 {
		return "-"
	}
	u := make([]string, len(ws))
	for i, w := range ws {
		if w.Used < 0 || w.Origin == provider.OriginDocumented || w.Origin == provider.OriginUnknown && w.Used == 0 {
			u[i] = "?"
			continue
		}
		u[i] = fmt.Sprintf("%.0f", w.Used*100)
	}
	return strings.Join(u, "/")
}

func nearestReset(ws []provider.Window, now time.Time) string {
	var best time.Time
	for _, w := range ws {
		if !w.ResetAt.IsZero() && (best.IsZero() || w.ResetAt.Before(best)) {
			best = w.ResetAt
		}
	}
	if best.IsZero() {
		return "-"
	}
	if best.Sub(now) > 20*time.Hour {
		return best.Local().Format("Mon 15:04")
	}
	return best.Local().Format("15:04")
}

func sourceText(p provider.Status) string {
	if p.Source != "" {
		return p.Source
	}
	set := map[string]bool{}
	for _, w := range p.Windows {
		set[w.Origin] = true
	}
	var o []string
	for k := range set {
		o = append(o, k)
	}
	sort.Strings(o)
	return nz(strings.Join(o, "+"))
}

// ---- limits ----

type limitRow struct {
	Provider string          `json:"provider"`
	Window   provider.Window `json:"window"`
	AsOf     time.Time       `json:"as_of,omitzero"`
}

type limitsOut struct {
	Ledger     []limitRow                   `json:"ledger"`
	Documented map[string][]provider.Window `json:"documented"`
}

func collectLimits(l army.Ledger, only []string) limitsOut {
	out := limitsOut{Ledger: []limitRow{}, Documented: map[string][]provider.Window{}}
	want := func(n string) bool {
		if len(only) == 0 {
			return true
		}
		for _, o := range only {
			if o == n {
				return true
			}
		}
		return false
	}
	for _, n := range l.Names() {
		if !want(n) {
			continue
		}
		en := l.Providers[n]
		ws := en.Measured
		at := en.MeasuredAt
		if len(ws) == 0 {
			ws, at = en.Status.Windows, en.Status.At
		}
		for _, w := range ws {
			out.Ledger = append(out.Ledger, limitRow{n, w, at})
		}
	}
	for _, n := range provider.Names() {
		if !want(n) {
			continue
		}
		if d, ok := provider.Get(n).(army.Documenter); ok {
			out.Documented[n] = d.Documented()
		}
	}
	return out
}

func renderLimits(e *Env, o limitsOut, now time.Time) string {
	s := e.St
	var b strings.Builder
	b.WriteString(s.Header.Render("Last known limits (ledger)") + "\n")
	if len(o.Ledger) == 0 {
		b.WriteString(s.Dim.Render("  empty: run `agentic army status`") + "\n")
	} else {
		rows := make([][]string, 0, len(o.Ledger))
		for _, r := range o.Ledger {
			rows = append(rows, []string{r.Provider, r.Window.Name, windowUsed([]provider.Window{r.Window}),
				nearestReset([]provider.Window{r.Window}, now), r.Window.Origin, ago(r.AsOf, now), r.Window.Note})
		}
		b.WriteString(s.Table([]string{"PROVIDER", "WINDOW", "USED%", "RESETS", "ORIGIN", "AS OF", "NOTE"}, rows, map[int]bool{2: true}))
	}
	b.WriteString("\n" + s.Header.Render("Documented limits (built in)") + "\n")
	names := make([]string, 0, len(o.Documented))
	for n := range o.Documented {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) == 0 {
		b.WriteString(s.Dim.Render("  none") + "\n")
	}
	for _, n := range names {
		for _, w := range o.Documented[n] {
			fmt.Fprintf(&b, "  %-10s %-7s %s\n", n, w.Name, s.Silver.Render(w.Note))
		}
	}
	return b.String()
}

func armyLimitsCmd(e *Env) *cobra.Command {
	var names []string
	cmd := &cobra.Command{
		Use:     "limits",
		Short:   "Last known limits from the ledger plus the documented limits (no probing)",
		Example: "  agentic army limits\n  agentic army limits -p gemini --json",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			l, err := army.Store{}.Load()
			if err != nil {
				return fmt.Errorf("ledger: %w", err)
			}
			o := collectLimits(l, names)
			if e.JSON {
				return e.PrintJSON(o)
			}
			fmt.Fprint(e.Out, renderLimits(e, o, time.Now()))
			return nil
		},
	}
	providerFlag(cmd, &names)
	return cmd
}

// ---- queue ----

func armyQueueCmd(e *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "queue",
		Short: "Waiting and running tasks derived from the session boards",
		Long: "waiting = todo rows whose deps are all done; running = doing rows whose runner is not\n" +
			"main; gated = todo rows still waiting on a dependency.",
		Example: "  agentic army queue --root ~/code/x",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			q, err := army.DeriveQueue(e.ProjectRoot())
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(q)
			}
			fmt.Fprint(e.Out, renderQueue(e, q))
			return nil
		},
	}
	return cmd
}

func renderQueue(e *Env, q army.Queue) string {
	s := e.St
	var b strings.Builder
	sect := func(title string, items []army.Item) {
		fmt.Fprintf(&b, "%s %s\n", s.Header.Render(title), s.Dim.Render(fmt.Sprintf("(%d)", len(items))))
		if len(items) == 0 {
			b.WriteString(s.Dim.Render("  none") + "\n")
			return
		}
		rows := make([][]string, 0, len(items))
		for _, it := range items {
			rows = append(rows, []string{it.Session, it.ID, httpTrunc(it.Task.Task, 50), nz(it.Runner), nz(it.Model), nz(it.Deps)})
		}
		for _, line := range strings.Split(strings.TrimRight(s.Table([]string{"SESSION", "ID", "TASK", "RUNNER", "MODEL", "DEPS"}, rows, nil), "\n"), "\n") {
			b.WriteString("  " + line + "\n")
		}
	}
	sect("Running", q.Running)
	sect("Waiting", q.Waiting)
	sect("Gated", q.Gated)
	return b.String()
}

// ---- health ----

func armyHealthCmd(e *Env) *cobra.Command {
	var names []string
	var probe bool
	cmd := &cobra.Command{
		Use:     "health",
		Short:   "Per-provider state, last error and ledger age",
		Long:    "Reads the ledger; --probe refreshes it first.",
		Example: "  agentic army health\n  agentic army health --probe --json",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if probe {
				armyProbe(c.Context(), e, names)
			}
			l, err := army.Store{}.Load()
			if err != nil {
				return fmt.Errorf("ledger: %w", err)
			}
			h := l.Health(time.Now(), provider.Names()...)
			if len(names) > 0 {
				h = filterHealth(h, names)
			}
			if e.JSON {
				return e.PrintJSON(h)
			}
			s := e.St
			rows := make([][]string, 0, len(h))
			for _, x := range h {
				age := "never"
				if x.AgeSec >= 0 {
					age = dur(time.Duration(x.AgeSec)*time.Second) + " ago"
				}
				er := "-"
				if x.LastError != "" {
					er = httpTrunc(x.LastError, 70) + " (" + ago(x.ErrorAt, time.Now()) + ")"
				}
				rows = append(rows, []string{x.Provider, nz(x.Kind), stateBadge(e, x.State), age, er})
			}
			fmt.Fprint(e.Out, s.Table([]string{"PROVIDER", "KIND", "STATE", "CHECKED", "LAST ERROR"}, rows, nil))
			return nil
		},
	}
	providerFlag(cmd, &names)
	cmd.Flags().BoolVar(&probe, "probe", false, "probe first (updates the ledger)")
	return cmd
}

func filterHealth(h []army.Health, names []string) []army.Health {
	var out []army.Health
	for _, x := range h {
		for _, n := range names {
			if x.Provider == n {
				out = append(out, x)
			}
		}
	}
	return out
}
