// Package config loads $XDG_CONFIG_HOME/claude-budget/config.json (all keys
// optional). Files from the older szmelc-budget layout are read as a fallback
// when the new ones do not exist yet; writes always go to the new paths.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/alert"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
)

const (
	// Name is the directory name under the XDG base dirs.
	Name = "claude-budget"
	// LegacyName is the pre-port directory name (read-only fallback).
	LegacyName = "szmelc-budget"
)

// Colors are hex strings; see ui-colors defaults in Default().
type Colors struct {
	Accent     string `json:"accent"`      // fills (white text on top)
	AccentText string `json:"accent_text"` // text/links on dark
	Danger     string `json:"danger"`
	DangerText string `json:"danger_text"`
	Silver     string `json:"silver"`
	Highlight  string `json:"highlight"` // aquamarine, black text, 1-2 per screen
	Bg         string `json:"bg"`
	Panel      string `json:"panel"`
	Raised     string `json:"raised"`
	Line       string `json:"line"`
	Dim        string `json:"dim"`
}

// Plan holds the `plan` constants (see internal/budget/plan). Env BP_* and
// command-line flags override these.
type Plan struct {
	Ratio  float64 `json:"ratio"`     // share of 7d one full 5h window costs
	Duty   float64 `json:"duty"`      // share of remaining hours with sessions running
	NMax   int     `json:"nmax"`      // agent ceiling
	B5     float64 `json:"b5"`        // 5h burn per agent per minute (fraction)
	Check  float64 `json:"check_min"` // minutes between agent checkpoints
	Spawn5 float64 `json:"spawn5"`    // u5 at/above which no new agents start
	Pause5 float64 `json:"pause5"`    // u5 at/above which everything pauses
	Stop7  float64 `json:"stop7"`     // u7 at/above which to run lean
}

// Config is the whole user config.
type Config struct {
	Source      string    `json:"source"`            // auto | free | oauth | probe | snapshots
	OAuthCreds  string    `json:"oauth_credentials"` // Claude Code credentials file ("" = default)
	OAuthCacheS int       `json:"oauth_cache_s"`     // usage-endpoint cache lifetime, seconds
	Snapshots   string    `json:"snapshots"`         // snapshots.jsonl written by the hook
	StateFile   string    `json:"state_file"`        // watch dedupe state
	ProbeCache  string    `json:"probe_cache"`       // last probe result
	ProbeCacheS int       `json:"probe_cache_s"`     // probe cache lifetime, seconds
	ClaudeCmd   string    `json:"claude_cmd"`        // claude binary used by the probe
	NotifyCmd   string    `json:"notify_cmd"`        // external notifier (dc-notify style args)
	WebhookURL  string    `json:"webhook_url"`       // Discord webhook (or env CLAUDE_BUDGET_WEBHOOK)
	PingUser    string    `json:"ping_user_id"`      // Discord user id to mention (or env CLAUDE_BUDGET_PING_USER)
	Thresholds  []float64 `json:"thresholds"`        // 7d alert steps
	PingFrom    float64   `json:"ping_from"`         // ping at/above this threshold (and on run-out)
	LeanMargin  float64   `json:"lean_margin"`       // pct pts above the pace line before "lean"
	H5Lean      float64   `json:"h5_lean"`           // 5h pct that alone means "lean"
	StaleAfter  string    `json:"stale_after"`       // Go duration, e.g. "20m"
	Refresh     string    `json:"tui_refresh"`       // TUI reload interval
	Plan        Plan      `json:"plan"`
	Colors      Colors    `json:"colors"`
}

func base(env string, fallback ...string) string {
	if d := os.Getenv(env); d != "" {
		return d
	}
	return filepath.Join(append([]string{home()}, fallback...)...)
}

// ConfigDir is $XDG_CONFIG_HOME/claude-budget.
func ConfigDir() string { return filepath.Join(base("XDG_CONFIG_HOME", ".config"), Name) }

// DataDir is $XDG_DATA_HOME/claude-budget (snapshots, watch state).
func DataDir() string { return filepath.Join(base("XDG_DATA_HOME", ".local", "share"), Name) }

// CacheDir is $XDG_CACHE_HOME/claude-budget (probe cache).
func CacheDir() string { return filepath.Join(base("XDG_CACHE_HOME", ".cache"), Name) }

// LegacyConfigPath is the old szmelc-budget config file.
func LegacyConfigPath() string {
	return filepath.Join(base("XDG_CONFIG_HOME", ".config"), LegacyName, "config.json")
}

// LegacyStateDir is where szmelc-budget kept its snapshots and watch state.
func LegacyStateDir() string {
	return filepath.Join(base("XDG_STATE_HOME", ".local", "state"), LegacyName)
}

// LegacyStateFile is the old watch-state.json (read when the new one is missing).
func LegacyStateFile() string { return filepath.Join(LegacyStateDir(), "watch-state.json") }

// Path is the config file to read: the new one, or the legacy one if only
// that exists.
func Path() string { return pick(filepath.Join(ConfigDir(), "config.json"), LegacyConfigPath()) }

// pick returns want unless it is missing and legacy exists.
func pick(want, legacy string) string {
	if exists(want) || !exists(legacy) {
		return want
	}
	return legacy
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func home() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}

// DefaultPlan are the prototype's constants.
func DefaultPlan() Plan {
	return Plan{Ratio: 0.20, Duty: 0.5, NMax: 8, B5: 0.0043, Check: 15, Spawn5: 0.80, Pause5: 0.89, Stop7: 0.90}
}

// Default is the built-in config.
func Default() Config {
	r := alert.DefaultRules()
	p := calc.DefaultParams()
	return Config{
		Source:      "auto",
		Snapshots:   pick(filepath.Join(DataDir(), "snapshots.jsonl"), filepath.Join(LegacyStateDir(), "snapshots.jsonl")),
		StateFile:   filepath.Join(DataDir(), "watch-state.json"),
		ProbeCache:  filepath.Join(CacheDir(), "probe.json"),
		ProbeCacheS: 300,
		OAuthCacheS: 60,
		ClaudeCmd:   "claude",
		NotifyCmd:   "dc-notify",
		Thresholds:  r.Thresholds,
		PingFrom:    r.PingFrom,
		LeanMargin:  p.LeanMargin,
		H5Lean:      p.H5Lean,
		StaleAfter:  p.StaleAfter.String(),
		Refresh:     "10s",
		Plan:        DefaultPlan(),
		Colors: Colors{
			Accent: "#105c5c", AccentText: "#1f8a8a", Danger: "#750f0f", DangerText: "#b83a3a",
			Silver: "#c0c0c0", Highlight: "#7fffd4", Bg: "#0b0b0b", Panel: "#131313",
			Raised: "#1b1b1b", Line: "#262626", Dim: "#6c6c6c",
		},
	}
}

// Load reads path (empty = Path()) over the defaults. A missing file is fine.
// Env CLAUDE_BUDGET_WEBHOOK / CLAUDE_BUDGET_PING_USER override the file.
func Load(path string) (Config, error) {
	c := Default()
	if path == "" {
		path = Path()
	}
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return c, err
	default:
		if err := json.Unmarshal(b, &c); err != nil {
			return c, fmt.Errorf("%s: %w", path, err)
		}
	}
	c.Snapshots, c.StateFile, c.ProbeCache = expand(c.Snapshots), expand(c.StateFile), expand(c.ProbeCache)
	c.OAuthCreds = expand(c.OAuthCreds)
	c.NotifyCmd, c.ClaudeCmd = expand(c.NotifyCmd), expand(c.ClaudeCmd)
	if v := os.Getenv("CLAUDE_BUDGET_WEBHOOK"); v != "" {
		c.WebhookURL = v
	}
	if v := os.Getenv("CLAUDE_BUDGET_PING_USER"); v != "" {
		c.PingUser = v
	}
	return c, nil
}

// StateReadPath is where watch reads its state: the configured file, or the
// legacy one while the configured one does not exist yet.
func (c Config) StateReadPath() string { return pick(c.StateFile, LegacyStateFile()) }

func expand(p string) string {
	if len(p) > 1 && p[:2] == "~/" {
		return filepath.Join(home(), p[2:])
	}
	return p
}

// ProbeTTL is the probe cache lifetime.
func (c Config) ProbeTTL() time.Duration {
	if c.ProbeCacheS < 0 {
		return 0
	}
	return time.Duration(c.ProbeCacheS) * time.Second
}

// Params converts to calc tuning.
func (c Config) Params() calc.Params {
	p := calc.DefaultParams()
	p.LeanMargin, p.H5Lean = c.LeanMargin, c.H5Lean
	if d, err := time.ParseDuration(c.StaleAfter); err == nil && d > 0 {
		p.StaleAfter = d
	}
	return p
}

// Rules converts to alert rules.
func (c Config) Rules() alert.Rules {
	return alert.Rules{Thresholds: c.Thresholds, PingFrom: c.PingFrom}
}

// RefreshEvery is the TUI reload interval.
func (c Config) RefreshEvery() time.Duration {
	if d, err := time.ParseDuration(c.Refresh); err == nil && d >= time.Second {
		return d
	}
	return 10 * time.Second
}
