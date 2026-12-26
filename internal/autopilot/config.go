package autopilot

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Limits are fractions (0..1) of the 5h and 7d windows.
type Limits struct {
	Spawn5         float64 `json:"spawn5"`           // no new regular workers; trickle phase starts
	Eco5           float64 `json:"eco5"`             // trickle phase drops to ECO
	Hold5          float64 `json:"hold5"`            // workers may only checkpoint and exit
	Kill5          float64 `json:"kill5"`            // stop every worker
	Hold7          float64 `json:"hold7"`            // same, 7d window
	Kill7          float64 `json:"kill7"`            //
	TrickleHold5   float64 `json:"trickle_hold5"`    // hold5 while only the trickle worker runs
	TrickleKill5   float64 `json:"trickle_kill5"`    // kill5 while only the trickle worker runs
	ResumeBelow5   float64 `json:"resume_below5"`    // u5 under this = the 5h window was reset
	Pause5         float64 `json:"pause5"`           // passed to the budget as BP_PAUSE5
	B5             float64 `json:"b5"`               // passed to the budget as BP_B5
	Ratio          float64 `json:"ratio"`            // passed as BP_RATIO; 0 = the budget's own default
	RatioUntil     string  `json:"ratio_until"`      // YYYY-MM-DD: ratio applies before this day ("" = always)
	RankWaitMin    int     `json:"rank_wait_min"`    // workers wait at most this long for the ranker
	CuratorEveryS  int     `json:"curator_every_s"`  // min seconds between curator runs
	RegulateEveryS int     `json:"regulate_every_s"` // pace regulator cadence (0 = off), see regulate.go
	Land5          float64 `json:"land5"`            // regulator: u5 to land on at the 5h reset
	Band5          float64 `json:"band5"`            // regulator: dead band around the landing target
	ReviewEveryS   int     `json:"review_every_s"`   // min seconds between daily review runs (0 = off)
	MaxAttempts    int     `json:"max_attempts"`     // runs without finishing before a task is blocked
	RuntimeMax     string  `json:"runtime_max"`      // systemd RuntimeMaxSec of a worker
	Nice           int     `json:"nice"`
}

// Models per mode (aliases the launcher understands).
type Models struct {
	High   string `json:"high"`
	Normal string `json:"normal"`
	Eco    string `json:"eco"`
}

// Commands are the external programs behind the built-in contracts.
type Commands struct {
	Tasks    string `json:"tasks"`    // sz-compatible task CLI
	Budget   string `json:"budget"`   // claude-budget
	Launcher string `json:"launcher"` // centrala
	Notify   string `json:"notify"`   // dc-notify-compatible; "" = silent
}

// Config is autopilot.json. Every field has a default; nothing personal is
// built in: wording for one owner belongs in PromptDir, tags in TopTags.
type Config struct {
	StateDir   string   `json:"state_dir"`
	PromptDir  string   `json:"prompt_dir"` // worker.md, trickle.md, curator.md, ranker.md override the built-ins
	Self       string   `json:"self"`       // how prompts, hooks and units call this tool
	Service    string   `json:"service"`    // systemd unit running `tick`
	Timer      string   `json:"timer"`
	Path       string   `json:"path"` // PATH of the tick and its workers
	Tag        string   `json:"tag"`  // tasks with this tag form the queue
	TopTags    []string `json:"top_tags"`
	Assignee   string   `json:"assignee"`    // name used to claim tasks
	MaxWorkers int      `json:"max_workers"` // `autopilot max N` overrides
	Mode       string   `json:"mode"`        // `autopilot mode X` overrides
	HoldAllow  []string `json:"hold_allow"`  // commands a worker may still run during a hold
	Models     Models   `json:"models"`
	Limits     Limits   `json:"limits"`
	Commands   Commands `json:"commands"`
}

func home() string { h, _ := os.UserHomeDir(); return h }

func xdg(env string, fallback ...string) string {
	if d := os.Getenv(env); d != "" {
		return d
	}
	return filepath.Join(append([]string{home()}, fallback...)...)
}

// ConfigPath is $AGENTIC_AUTOPILOT_CONFIG, else <config>/agentic/autopilot.json.
func ConfigPath() string {
	if p := os.Getenv("AGENTIC_AUTOPILOT_CONFIG"); p != "" {
		return p
	}
	return filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "agentic", "autopilot.json")
}

// DefaultConfig is the built-in configuration.
func DefaultConfig() Config {
	return Config{
		StateDir:   filepath.Join(xdg("XDG_STATE_HOME", ".local", "state"), "agentic", "autopilot"),
		PromptDir:  filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "agentic", "autopilot", "prompts"),
		Self:       "agentic autopilot",
		Service:    "agentic-autopilot.service",
		Timer:      "agentic-autopilot.timer",
		Path:       filepath.Join(home(), ".local/bin") + ":/usr/local/bin:/usr/bin:/bin",
		Tag:        "autopilot",
		TopTags:    []string{"top"},
		Assignee:   "autopilot",
		MaxWorkers: 2,
		Mode:       "AUTO",
		HoldAllow:  []string{"git", "sz", "centrala", "dc-notify"},
		Models:     Models{High: "opus", Normal: "sonnet", Eco: "haiku"},
		Limits: Limits{Spawn5: 0.88, Eco5: 0.95, Hold5: 0.97, Kill5: 0.99, Hold7: 0.985, Kill7: 0.993,
			TrickleHold5: 0.995, TrickleKill5: 0.999, ResumeBelow5: 0.5, Pause5: 0.97, B5: 0.0054,
			RankWaitMin: 30, CuratorEveryS: 600, RegulateEveryS: 1800, Land5: 0.95, Band5: 0.05, ReviewEveryS: 86400, MaxAttempts: 4, RuntimeMax: "4h", Nice: 5},
		Commands: Commands{Tasks: "sz", Budget: "claude-budget", Launcher: "centrala", Notify: "dc-notify"},
	}
}

// LoadConfig reads path over the defaults (a missing file is fine), then the
// AP_* / BP_* environment.
func LoadConfig(path string) (Config, error) {
	c := DefaultConfig()
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return c, err
	}
	if err == nil {
		if err := json.Unmarshal(b, &c); err != nil {
			return c, fmt.Errorf("%s: %w", path, err)
		}
	}
	c.StateDir, c.PromptDir = expand(c.StateDir), expand(c.PromptDir)
	if err := c.env(os.Getenv); err != nil {
		return c, err
	}
	return c, c.check()
}

func expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		return home() + p[1:]
	}
	return p
}

func (c *Config) env(get func(string) string) error {
	for k, p := range map[string]*float64{
		"AP_ECO5": &c.Limits.Eco5, "AP_HOLD5": &c.Limits.Hold5, "AP_KILL5": &c.Limits.Kill5,
		"AP_HOLD7": &c.Limits.Hold7, "AP_KILL7": &c.Limits.Kill7,
		"AP_THOLD5": &c.Limits.TrickleHold5, "AP_TKILL5": &c.Limits.TrickleKill5,
		"BP_SPAWN5": &c.Limits.Spawn5, "BP_PAUSE5": &c.Limits.Pause5, "BP_B5": &c.Limits.B5,
	} {
		if v := get(k); v != "" {
			f, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return fmt.Errorf("%s=%q: not a number", k, v)
			}
			*p = f
		}
	}
	if v := get("BP_RATIO"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return fmt.Errorf("BP_RATIO=%q: not a number", v)
		}
		c.Limits.Ratio, c.Limits.RatioUntil = f, ""
	}
	for k, p := range map[string]*string{"AP_MODEL": &c.Models.High, "AP_MODEL_NORMAL": &c.Models.Normal, "AP_MODEL_ECO": &c.Models.Eco} {
		if v := get(k); v != "" {
			*p = v
		}
	}
	return nil
}

func (c Config) check() error {
	l := c.Limits
	switch {
	case c.StateDir == "" || c.Self == "" || c.Service == "" || c.Tag == "" || c.Assignee == "":
		return errors.New("autopilot config: state_dir, self, service, tag and assignee must be set")
	case !ValidMode(c.Mode):
		return fmt.Errorf("autopilot config: mode %q: want one of %s", c.Mode, strings.Join(Modes, " "))
	case !(l.Spawn5 > 0 && l.Hold5 > 0 && l.Hold5 <= l.Kill5 && l.Kill5 <= 1 && l.Hold7 > 0 && l.Hold7 <= l.Kill7 && l.Kill7 <= 1 &&
		l.TrickleHold5 > 0 && l.TrickleHold5 <= l.TrickleKill5 && l.TrickleKill5 <= 1):
		return errors.New("autopilot config: limits must satisfy 0 < hold <= kill <= 1 (5h, 7d, trickle)")
	case l.MaxAttempts < 1:
		return errors.New("autopilot config: max_attempts must be >= 1")
	}
	if l.RatioUntil != "" {
		if _, err := time.ParseInLocation(time.DateOnly, l.RatioUntil, time.Local); err != nil {
			return fmt.Errorf("autopilot config: ratio_until: %w", err)
		}
	}
	return nil
}

// BudgetEnv is the BP_* environment for the budget command and the workers.
// BP_RATIO is present only while Ratio applies.
func (c Config) BudgetEnv(now time.Time) []string {
	var out []string
	l := c.Limits
	if l.Ratio > 0 {
		end, err := time.ParseInLocation(time.DateOnly, l.RatioUntil, time.Local)
		if l.RatioUntil == "" || (err == nil && now.Before(end)) {
			out = append(out, "BP_RATIO="+num(l.Ratio))
		}
	}
	return append(out, "BP_PAUSE5="+num(l.Pause5), "BP_SPAWN5="+num(l.Spawn5), "BP_B5="+num(l.B5))
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
