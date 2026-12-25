// Package cli wires the cobra command tree.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/muesli/termenv"
	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/config"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/snap"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/source"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/ui"
)

// Version is set by -ldflags "-X .../cli.Version=...".
var Version = "dev"

type env struct {
	cfgPath  string
	file     string
	noColor  bool
	src      string
	fresh    bool
	cfg      config.Config
	st       ui.Styles
	run      source.Runner // nil = exec (tests inject a fake)
	usageURL string        // "" = source.UsageURL (tests inject a fake server)
}

func (e *env) load() error {
	c, err := config.Load(e.cfgPath)
	if err != nil {
		return err
	}
	if e.file != "" {
		c.Snapshots = e.file
	}
	if e.src == "" {
		e.src = c.Source
	}
	if !source.Valid(e.src) {
		return fmt.Errorf("--source %q: want one of %s", e.src, strings.Join(source.Names, ", "))
	}
	if e.noColor || !ui.ColorWanted() {
		ui.DisableColor()
	}
	e.cfg, e.st = c, ui.New(c.Colors)
	return nil
}

// probe is the live source built from the config.
func (e *env) probe() *source.ProbeSource {
	cache := filepath.Dir(config.CacheDir())
	return &source.ProbeSource{Cmd: e.cfg.ClaudeCmd, Dir: cache, Cache: e.cfg.ProbeCache,
		TTL: e.probeTTL(), Run: e.run}
}

// probeTTL honors BP_CACHE_S (prototype compatibility) over the config.
func (e *env) probeTTL() time.Duration {
	if v := os.Getenv("BP_CACHE_S"); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n >= 0 {
			return time.Duration(n) * time.Second
		}
	}
	return e.cfg.ProbeTTL()
}

// oauth is the zero-token usage-endpoint source built from the config.
func (e *env) oauth() *source.OAuthSource {
	ttl := time.Duration(e.cfg.OAuthCacheS) * time.Second
	return &source.OAuthSource{Creds: e.cfg.OAuthCreds, URL: e.usageURL,
		Cache: filepath.Join(config.CacheDir(), "oauth.json"), TTL: ttl}
}

// liveSource is the live part of the chain: oauth, probe, or (auto) oauth
// then probe. nil for snapshots.
func (e *env) liveSource() source.Source {
	switch e.src {
	case source.Snapshots:
		return nil
	case source.OAuth:
		return e.oauth()
	case source.Probe:
		return e.probe()
	}
	return &source.Fallback{Primary: e.oauth(), Secondary: e.probe()}
}

// source returns the selected Source (auto = oauth, probe, then snapshots).
func (e *env) source() source.Source {
	snaps := &source.SnapshotSource{Path: e.cfg.Snapshots, Params: e.cfg.Params()}
	if e.src == source.Snapshots {
		return snaps
	}
	if e.src != source.Auto {
		return e.liveSource()
	}
	return &source.Fallback{Primary: e.liveSource(), Secondary: snaps}
}

// srcLabel names where a live reading came from.
func srcLabel(r calc.Reading) string {
	if r.Src == source.OAuthSrc {
		return "oauth"
	}
	return "probe"
}

// live returns the live reading for the overlay (nil when the source is
// snapshots or every live source failed under auto) and a label.
func (e *env) live(now time.Time) (*calc.Reading, string, error) {
	ls := e.liveSource()
	if ls == nil {
		return nil, "snapshots", nil
	}
	r, err := ls.Read(context.Background(), now, e.fresh)
	if err != nil {
		if e.src != source.Auto {
			return nil, "", fmt.Errorf("%s: %w", e.src, err)
		}
		return nil, "snapshots (live sources failed)", nil
	}
	label := srcLabel(r)
	if r.Cached {
		label += fmt.Sprintf(" (cached %s ago)", calc.Dur(now.Sub(r.At)))
	}
	return &r, label, nil
}

// status computes the status now: snapshot history (last 8 days) for burn
// rates, the live probe reading on top for the current values.
func (e *env) status(now time.Time) (calc.Status, []snap.Snapshot, error) {
	snaps, err := snap.Load(e.cfg.Snapshots, now.Add(-8*24*time.Hour).Unix())
	if err != nil {
		return calc.Status{}, nil, err
	}
	st := calc.Compute(snaps, now, e.cfg.Params())
	r, label, err := e.live(now)
	if err != nil {
		return st, snaps, err
	}
	if r != nil {
		st = calc.ApplyLive(st, *r, now, e.cfg.Params())
	}
	st.Source = label
	return st, snaps, nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// Execute runs the CLI.
func Execute() int {
	e := &env{}
	root := &cobra.Command{
		Use:   "claude-budget",
		Short: "Track Claude Code 5h/7d usage limits and pace the weekly budget",
		Long: "claude-budget reads the Claude Code 5-hour and 7-day usage windows and tells you\n" +
			"how fast they burn, where the weekly one lands at reset, how much you may spend\n" +
			"per day, and (plan) how many agents at which effort to run right now.\n\n" +
			"Data sources (--source): oauth = the subscription usage endpoint, read with the\n" +
			"Claude Code OAuth token (free, exact; cached oauth_cache_s seconds, never refreshed);\n" +
			"probe = one tiny live request (haiku, no tools), cached probe_cache_s seconds;\n" +
			"snapshots = the statusline hook's samples (free, but they lag and undercount);\n" +
			"auto = oauth, then probe, then snapshots.",
		SilenceUsage:      true,
		SilenceErrors:     true,
		Version:           Version,
		PersistentPreRunE: func(*cobra.Command, []string) error { return e.load() },
	}
	pf := root.PersistentFlags()
	pf.StringVar(&e.cfgPath, "config", "", "config file (default "+config.Path()+")")
	pf.StringVar(&e.file, "file", "", "snapshots file (default from config)")
	pf.BoolVar(&e.noColor, "no-color", false, "disable colors (also NO_COLOR)")
	pf.StringVar(&e.src, "source", "", "data source: auto|oauth|probe|snapshots (default from config: auto)")
	pf.BoolVar(&e.fresh, "fresh", false, "skip the live caches (one new oauth/probe request)")
	_ = root.RegisterFlagCompletionFunc("source", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return source.Names, cobra.ShellCompDirectiveNoFileComp
	})

	root.AddCommand(nowCmd(e), historyCmd(e), watchCmd(e), ecoCmd(e), planCmd(e), tuiCmd(e), pruneCmd(e), configCmd(e))
	styleHelp(root)

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "claude-budget:", err)
		return 1
	}
	return 0
}

// styleHelp colors cobra's help/usage output per command.
func styleHelp(root *cobra.Command) {
	paint := func(code string) func(string) string {
		return func(s string) string {
			if !ui.ColorWanted() || hasFlag("--no-color") || termenv.NewOutput(os.Stdout).Profile == termenv.Ascii {
				return s
			}
			return "\x1b[" + code + "m" + s + "\x1b[0m"
		}
	}
	cobra.AddTemplateFunc("hdr", paint("1;38;2;31;138;138"))
	cobra.AddTemplateFunc("cmd", paint("38;2;192;192;192"))
	cobra.AddTemplateFunc("dim", paint("38;2;108;108;108"))
	root.SetUsageTemplate(`{{hdr "Usage:"}}{{if .Runnable}}
  {{cmd .UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{cmd .CommandPath}} [command]{{end}}{{if gt (len .Aliases) 0}}

{{hdr "Aliases:"}}
  {{.NameAndAliases}}{{end}}{{if .HasExample}}

{{hdr "Examples:"}}
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}

{{hdr "Commands:"}}{{range .Commands}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{cmd (rpad .Name .NamePadding)}} {{dim .Short}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

{{hdr "Flags:"}}
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

{{hdr "Global Flags:"}}
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableSubCommands}}

{{dim (printf "Use \"%s [command] --help\" for more information about a command." .CommandPath)}}{{end}}
`)
}

func hasFlag(name string) bool {
	for _, a := range os.Args[1:] {
		if a == name || strings.HasPrefix(a, name+"=") {
			return true
		}
	}
	return false
}
