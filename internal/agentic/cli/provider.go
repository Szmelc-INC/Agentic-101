package cli

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/army"
	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

func init() { Register(90, providerCmd) }

type providerRow struct {
	Name    string    `json:"name"`
	Kind    string    `json:"kind"`
	KeyEnv  []string  `json:"key_env,omitempty"`
	KeySet  *bool     `json:"key_set,omitempty"` // never the key itself
	State   string    `json:"state"`             // last known, from the ledger
	Checked time.Time `json:"checked_at,omitzero"`
}

func providerCmd(e *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "provider",
		Short: "List, probe and show limits of providers",
		Long: "Providers are the sources of limits and health (claude, groq, gemini, openrouter, ollama, zai).\n" +
			"A probe is cheap and costs no generation tokens; it updates the ledger.",
		Example: "  agentic provider list\n  agentic provider probe ollama\n  agentic provider limits groq --json",
		Args:    cobra.NoArgs,
		RunE:    func(c *cobra.Command, _ []string) error { return c.Help() },
	}
	nameArg := func(c *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		return provider.Names(), cobra.ShellCompDirectiveNoFileComp
	}
	list := &cobra.Command{
		Use:     "list",
		Short:   "Registered providers with last known state (no probing)",
		Example: "  agentic provider list --json",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			l, err := army.Store{}.Load()
			if err != nil {
				return fmt.Errorf("ledger: %w", err)
			}
			var rows []providerRow
			for _, n := range provider.Names() {
				r := providerRow{Name: n, Kind: "-", State: provider.StateUnknown}
				if d, ok := provider.Get(n).(army.Described); ok {
					r.Kind, r.KeyEnv = d.Kind(), d.KeyEnv()
					if len(r.KeyEnv) > 0 {
						set := false
						for _, v := range r.KeyEnv {
							set = set || os.Getenv(v) != ""
						}
						r.KeySet = &set
					}
				}
				if en, ok := l.Providers[n]; ok {
					r.State, r.Checked = en.Status.State, en.Status.At
					if r.Kind == "-" {
						r.Kind = en.Status.Kind
					}
				}
				rows = append(rows, r)
			}
			if e.JSON {
				return e.PrintJSON(rows)
			}
			tr := make([][]string, 0, len(rows))
			for _, r := range rows {
				key := "-"
				if r.KeySet != nil {
					key = "$" + strings.Join(r.KeyEnv, " | $") + ": missing"
					if *r.KeySet {
						key = "$" + strings.Join(r.KeyEnv, " | $") + ": set"
					}
				}
				tr = append(tr, []string{r.Name, r.Kind, key, stateBadge(e, r.State), ago(r.Checked, time.Now())})
			}
			fmt.Fprint(e.Out, e.St.Table([]string{"NAME", "KIND", "KEY", "LAST STATE", "CHECKED"}, tr, nil))
			return nil
		},
	}
	probe := &cobra.Command{
		Use:               "probe [name...]",
		Short:             "Probe providers now (all when no name) and update the ledger",
		Example:           "  agentic provider probe ollama\n  agentic provider probe groq gemini --json",
		ValidArgsFunction: nameArg,
		RunE: func(c *cobra.Command, args []string) error {
			r := armyProbe(c.Context(), e, args)
			if e.JSON {
				return e.PrintJSON(r.Providers)
			}
			for _, p := range r.Providers {
				fmt.Fprint(e.Out, renderProvider(e, p))
			}
			return nil
		},
	}
	limits := &cobra.Command{
		Use:               "limits <name>",
		Short:             "Last known limits (ledger) and documented limits of one provider",
		Example:           "  agentic provider limits gemini",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: nameArg,
		RunE: func(c *cobra.Command, args []string) error {
			if provider.Get(args[0]) == nil {
				return fmt.Errorf("unknown provider %q (have: %s)", args[0], strings.Join(provider.Names(), ", "))
			}
			l, err := army.Store{}.Load()
			if err != nil {
				return fmt.Errorf("ledger: %w", err)
			}
			o := collectLimits(l, args)
			if e.JSON {
				return e.PrintJSON(o)
			}
			fmt.Fprint(e.Out, renderLimits(e, o, time.Now()))
			return nil
		},
	}
	cmd.AddCommand(list, probe, limits)
	return cmd
}

// renderProvider is the detail view of one Status.
func renderProvider(e *Env, p provider.Status) string {
	s := e.St
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s  %s  %s\n", s.Title.Render(p.Provider), stateBadge(e, p.State), s.Dim.Render(nz(p.Kind)), s.Dim.Render("source "+nz(p.Source)))
	if p.Summary != "" {
		fmt.Fprintf(&b, "  %s\n", s.Silver.Render(p.Summary))
	}
	for _, w := range p.Windows {
		bar := s.Dim.Render("no usage data")
		if w.Used >= 0 && w.Origin != provider.OriginDocumented {
			bar = s.Gauge(w.Used*100, -1, 20) + " " + s.Pct(w.Used*100, 101)
		}
		fmt.Fprintf(&b, "  %-7s %s  %s %s\n", w.Name, bar, s.Dim.Render("["+w.Origin+"]"), s.Dim.Render(strings.TrimSpace(resetText(w.ResetAt, p.At)+" "+w.Note)))
	}
	if p.Err != "" {
		fmt.Fprintf(&b, "  %s\n", s.Danger.Render(p.Err))
	}
	return b.String()
}
