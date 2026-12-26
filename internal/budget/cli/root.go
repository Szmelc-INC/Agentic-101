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
	case source.OAuth, source.Free:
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
	if !e.fallsBack() {
		return e.liveSource()
	}
	return &source.Fallback{Primary: e.liveSource(), Secondary: snaps}
}

// fallsBack reports whether the source ends in snapshots when live fails.
func (e *env) fallsBack() bool { return e.src == source.Auto || e.src == source.Free }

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
		if !e.fallsBack() {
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
	st, snaps, _, err := e.statusReading(now)
	return st, snaps, err
}

// statusReading is status plus the live reading it used (nil when the source
// is snapshots or every live source failed under auto), so a caller that also
// needs the plan reads the live source only once.
func (e *env) statusReading(now time.Time) (calc.Status, []snap.Snapshot, *calc.Reading, error) {
	snaps, err := snap.Load(e.cfg.Snapshots, now.Add(-8*24*time.Hour).Unix())
	if err != nil {
		return calc.Status{}, nil, nil, err
	}
	st := calc.Compute(snaps, now, e.cfg.Params())
	r, label, err := e.live(now)
	if err != nil {
		return st, snaps, nil, err
	}
	if r != nil {
		st = calc.ApplyLive(st, *r, now, e.cfg.Params())
	}
	st.Source = label
	return st, snaps, r, nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// NewRoot builds the command tree (also mounted as `agentic budget`).
func NewRoot() *cobra.Command {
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
			"auto = oauth, then probe, then snapshots; free = oauth, then snapshots (never\n" +
			"spends tokens: for timers).",
		SilenceUsage:      true,
		SilenceErrors:     true,
		Version:           Version,
		PersistentPreRunE: func(*cobra.Command, []string) error { return e.load() },
	}
	pf := root.PersistentFlags()
	pf.StringVar(&e.cfgPath, "config", "", "config file (default "+config.Path()+")")
	pf.StringVar(&e.file, "file", "", "snapshots file (default from config)")
	pf.BoolVar(&e.noColor, "no-color", false, "disable colors (also NO_COLOR)")
	pf.StringVar(&e.src, "source", "", "data source: auto|free|oauth|probe|snapshots (default from config: auto)")
	pf.BoolVar(&e.fresh, "fresh", false, "skip the live caches (one new oauth/probe request)")
	_ = root.RegisterFlagCompletionFunc("source", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return source.Names, cobra.ShellCompDirectiveNoFileComp
	})

	root.AddCommand(nowCmd(e), historyCmd(e), watchCmd(e), ecoCmd(e), planCmd(e), routeCmd(e), tuiCmd(e), pruneCmd(e), configCmd(e))
	ui.StyleHelp(root)
	return root
}

// Execute runs the CLI.
func Execute() int {
	if err := NewRoot().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "claude-budget:", err)
		return 1
	}
	return 0
}
