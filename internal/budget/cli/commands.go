package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/alert"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/config"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/snap"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/source"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/tui"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/ui"
)

func nowCmd(e *env) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:     "now",
		Short:   "Current 5h/7d usage, burn rates, projection and pace",
		Example: "  claude-budget now\n  claude-budget now --json | jq .projected_d7_at_reset",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			st, _, err := e.status(time.Now())
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(st)
			}
			fmt.Println(e.st.Title.Render("claude-budget") + " " + e.st.Dim.Render("Claude Code usage limits"))
			fmt.Println()
			fmt.Println(e.st.Summary(st, 28))
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print the full status as JSON")
	return c
}

func historyCmd(e *env) *cobra.Command {
	var (
		days   int
		step   time.Duration
		asJSON bool
	)
	c := &cobra.Command{
		Use:     "history",
		Short:   "Usage history as an aligned table plus a 7d sparkline",
		Example: "  claude-budget history\n  claude-budget history --days 7 --step 12h",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if days < 1 {
				return fmt.Errorf("--days must be >= 1")
			}
			now := time.Now()
			snaps, err := snap.Load(e.cfg.Snapshots, now.Add(-time.Duration(days)*24*time.Hour).Unix())
			if err != nil {
				return err
			}
			if step <= 0 {
				step = calc.AutoStep(days)
			}
			rows := calc.Buckets(snaps, now.Add(-time.Duration(days)*24*time.Hour), now, step)
			if asJSON {
				return printJSON(rows)
			}
			fmt.Print(e.history(rows, step))
			return nil
		},
	}
	c.Flags().IntVarP(&days, "days", "d", 1, "days of history")
	c.Flags().DurationVar(&step, "step", 0, "bucket size (default: 1h/3h/6h by --days)")
	c.Flags().BoolVar(&asJSON, "json", false, "print buckets as JSON")
	return c
}

func (e *env) history(rows []calc.Row, step time.Duration) string {
	var vals []*float64
	var table [][]string
	pct := func(v *float64) string {
		if v == nil {
			return e.st.Dim.Render("—")
		}
		return fmt.Sprintf("%.0f%%", *v)
	}
	layout := "Mon 15:04"
	for _, r := range rows {
		vals = append(vals, r.D7)
		if r.Samples == 0 {
			continue
		}
		delta := e.st.Dim.Render("—")
		switch {
		case r.Reset:
			delta = e.st.Accent.Render("reset")
		case r.Delta != nil && *r.Delta > 0:
			delta = e.st.Silver.Render(fmt.Sprintf("+%.0f", *r.Delta))
		case r.Delta != nil:
			delta = e.st.Dim.Render(fmt.Sprintf("%+.0f", *r.Delta))
		}
		table = append(table, []string{r.Start.Local().Format(layout), pct(r.H5), pct(r.D7), delta, fmt.Sprint(r.Samples)})
	}
	out := e.st.Title.Render("claude-budget history") + " " + e.st.Dim.Render(fmt.Sprintf("%d buckets of %s", len(rows), calc.Dur(step))) + "\n\n"
	if len(table) == 0 {
		return out + e.st.Dim.Render("no snapshots in range") + "\n"
	}
	out += e.st.Table([]string{"from", "5h", "7d", "Δ7d", "samples"}, table, map[int]bool{1: true, 2: true, 3: true, 4: true})
	out += "\n" + e.st.Silver.Render("7d ") + e.st.Accent.Render(calc.Sparkline(vals)) + e.st.Dim.Render("  (0..100%, one cell per "+calc.Dur(step)+")") + "\n"
	return out
}

func watchCmd(e *env) *cobra.Command {
	var dry bool
	c := &cobra.Command{
		Use:   "watch",
		Short: "One alert check (for the systemd timer): thresholds, run-out, reset",
		Long: "Checks once and sends alerts (Discord webhook or notify_cmd) when the 7d window crosses a threshold\n" +
			"(default 50/75/90%), when the projection runs out before the reset, and when the\n" +
			"window resets. Each alert fires once per window (state in watch-state.json).",
		Example: "  claude-budget watch --dry-run",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			now := time.Now()
			st, _, err := e.status(now)
			if err != nil {
				return err
			}
			prev, err := alert.Load(e.cfg.StateReadPath())
			if err != nil {
				return err
			}
			alerts, next := alert.Evaluate(st, prev, e.cfg.Rules())
			var failed int
			for _, a := range alerts {
				tag := fmt.Sprintf("[%s]", a.Severity)
				if a.Ping {
					tag += " ping"
				}
				if dry {
					fmt.Printf("would send %s %s: %s\n", tag, a.Title, a.Desc)
					continue
				}
				if err := notify(e.cfg, a); err != nil {
					failed++
					fmt.Fprintf(os.Stderr, "notify %s failed: %v\n", a.ID, err)
					continue
				}
				next.Mark(a)
				fmt.Printf("sent %s %s\n", tag, a.Title)
			}
			if len(alerts) == 0 {
				fmt.Println("no alerts · " + oneLine(st))
			}
			if dry {
				fmt.Println("dry run: state not changed")
				return nil
			}
			if err := alert.Save(e.cfg.StateFile, next); err != nil {
				return err
			}
			autoPrune(e.cfg.Snapshots)
			if failed > 0 {
				return fmt.Errorf("%d alert(s) not delivered, will retry", failed)
			}
			return nil
		},
	}
	c.Flags().BoolVarP(&dry, "dry-run", "n", false, "show which alerts would fire; send nothing, keep state")
	return c
}

func oneLine(st calc.Status) string {
	if !st.HaveData {
		return st.Reason
	}
	return fmt.Sprintf("7d %.0f%% · 5h %.0f%% · %s", st.D7, st.H5, st.Reason)
}

// notify sends the alert to the Discord webhook when one is configured,
// otherwise runs notify_cmd (no shell) with dc-notify style arguments:
// -t TITLE -d DESC -s ok|warn|fail [-F "name|value"]... [-p].
func notify(c config.Config, a alert.Alert) error {
	if c.WebhookURL != "" {
		return postWebhook(c.WebhookURL, c.PingUser, a)
	}
	cmd := c.NotifyCmd
	if cmd == "" {
		return fmt.Errorf("no notifier: set webhook_url (or CLAUDE_BUDGET_WEBHOOK) or notify_cmd")
	}
	if _, err := exec.LookPath(cmd); err != nil {
		return fmt.Errorf("notify_cmd %q not found; set webhook_url (or CLAUDE_BUDGET_WEBHOOK)", cmd)
	}
	args := []string{"-t", a.Title, "-d", a.Desc, "-s", a.Severity}
	for _, f := range a.Fields {
		args = append(args, "-F", f[0]+"|"+f[1])
	}
	if a.Ping {
		args = append(args, "-p")
	}
	out, err := exec.Command(cmd, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

func ecoCmd(e *env) *cobra.Command {
	var asJSON, exitCode bool
	c := &cobra.Command{
		Use:   "eco-hint",
		Short: "One line for scripts/skills: LEAN or OK, and why",
		Long: "Prints one line starting with LEAN, OK or UNKNOWN. LEAN means the 7d usage is\n" +
			"above the even-pace line, the projection runs out before reset, or the 5h\n" +
			"window is nearly full. With --exit-code, LEAN exits 10 (OK/UNKNOWN exit 0).",
		Example: "  claude-budget eco-hint\n  claude-budget eco-hint --exit-code >/dev/null || echo 'run lean'",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			st, _, err := e.status(time.Now())
			if err != nil {
				return err
			}
			if asJSON {
				err = printJSON(map[string]any{"lean": st.Lean, "have_data": st.HaveData, "reason": st.Reason,
					"d7_pct": st.D7, "pace_pct_per_day": st.PacePerDay, "projected": st.Projected, "line": ui.EcoLine(st)})
			} else {
				fmt.Println(ui.EcoLine(st))
			}
			if err == nil && exitCode && st.Lean {
				os.Exit(10)
			}
			return err
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	c.Flags().BoolVar(&exitCode, "exit-code", false, "exit 10 when LEAN")
	return c
}

func tuiCmd(e *env) *cobra.Command {
	return &cobra.Command{
		Use:   "tui",
		Short: "Live dashboard (F1 help, : commands, q quit)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			// A failed probe is not cached; wait one cache lifetime before
			// retrying so the 10 s refresh cannot fire a request each time.
			var failedAt time.Time
			return tui.Run(e.cfg, e.st, func(now time.Time) (*calc.Reading, string) {
				if !failedAt.IsZero() && now.Sub(failedAt) < max(e.probeTTL(), time.Minute) {
					return nil, "snapshots (probe failed, retry later)"
				}
				r, label, err := e.live(now)
				if err != nil || r == nil && e.src != source.Snapshots {
					failedAt = now
				}
				if err != nil {
					return nil, "snapshots (" + err.Error() + ")"
				}
				return r, label
			})
		},
	}
}

func pruneCmd(e *env) *cobra.Command {
	var keep int
	c := &cobra.Command{
		Use:   "prune",
		Short: "Drop snapshots older than --keep-days (watch does this when the file passes 8 MiB)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			n, err := prune(e.cfg.Snapshots, keep)
			if err == nil {
				fmt.Printf("dropped %d snapshot(s) older than %d days\n", n, keep)
			}
			return err
		},
	}
	c.Flags().IntVar(&keep, "keep-days", 35, "days of snapshots to keep")
	return c
}

func autoPrune(path string) {
	if fi, err := os.Stat(path); err == nil && fi.Size() > 8<<20 {
		if _, err := prune(path, 35); err != nil {
			fmt.Fprintln(os.Stderr, "prune:", err)
		}
	}
}

// prune rewrites path keeping lines newer than keep days (temp + rename).
// A hook line appended during the rewrite may be lost; that is one sample.
func prune(path string, keep int) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	cut := time.Now().Add(-time.Duration(keep) * 24 * time.Hour).Unix()
	tmp, err := os.CreateTemp(filepath.Dir(path), ".snapshots-*")
	if err != nil {
		return 0, err
	}
	w := bufio.NewWriter(tmp)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	dropped := 0
	for sc.Scan() {
		var s struct {
			TS int64 `json:"ts"`
		}
		if json.Unmarshal(sc.Bytes(), &s) != nil || s.TS < cut {
			dropped++
			continue
		}
		w.Write(append(sc.Bytes(), '\n'))
	}
	if err := sc.Err(); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return 0, err
	}
	if err := w.Flush(); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return 0, err
	}
	tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	return dropped, os.Rename(tmp.Name(), path)
}

func configCmd(e *env) *cobra.Command {
	return &cobra.Command{
		Use:   "config",
		Short: "Print the effective config as JSON (save it to " + config.Path() + " to edit)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			c := e.cfg
			if c.WebhookURL != "" {
				c.WebhookURL = "(set, hidden)"
			}
			return printJSON(c)
		},
	}
}
