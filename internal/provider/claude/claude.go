// Package claude adapts claude-budget (internal/budget) to the provider
// contract: the Claude subscription's 5h and 7d windows plus the agent plan.
package claude

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/config"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/source"
	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

// Name is the registry name.
const Name = "claude"

func init() { provider.Register(Name, func() provider.Source { return New() }) }

// Source reads claude-budget's configured chain (auto = oauth, probe,
// snapshots) and runs its plan.
type Source struct {
	Config string                              // claude-budget config ("" = default path)
	Now    func() time.Time                    // nil = time.Now
	Chain  func(c config.Config) source.Source // nil = Chain (tests inject)
}

// New returns the default Source.
func New() *Source { return &Source{} }

// Name implements provider.Source.
func (s *Source) Name() string { return Name }

// Chain builds the reading chain claude-budget uses for c.Source.
func Chain(c config.Config) source.Source {
	snaps := &source.SnapshotSource{Path: c.Snapshots, Params: c.Params()}
	oauth := &source.OAuthSource{Creds: c.OAuthCreds, Cache: filepath.Join(config.CacheDir(), "oauth.json"),
		TTL: time.Duration(c.OAuthCacheS) * time.Second}
	probe := &source.ProbeSource{Cmd: c.ClaudeCmd, Dir: filepath.Dir(config.CacheDir()), Cache: c.ProbeCache,
		TTL: c.ProbeTTL()}
	switch c.Source {
	case source.Free:
		return &source.Fallback{Primary: oauth, Secondary: snaps}
	case source.OAuth:
		return oauth
	case source.Probe:
		return probe
	case source.Snapshots:
		return snaps
	}
	return &source.Fallback{Primary: &source.Fallback{Primary: oauth, Secondary: probe}, Secondary: snaps}
}

// Probe implements provider.Source.
func (s *Source) Probe(ctx context.Context) (provider.Status, error) {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	st := provider.Status{Provider: Name, Kind: provider.KindSubscription, State: provider.StateUnknown, At: now}
	path := s.Config
	if path == "" {
		path = config.Path()
	}
	c, err := config.Load(path)
	if err != nil {
		return st, err
	}
	chain := s.Chain
	if chain == nil {
		chain = Chain
	}
	r, err := chain(c).Read(ctx, now, false)
	if err != nil {
		return st, err
	}
	p := c.Plan
	k, err := plan.Consts{Ratio: p.Ratio, Duty: p.Duty, NMax: p.NMax, B5: p.B5, Check: p.Check,
		Spawn5: p.Spawn5, Pause5: p.Pause5, Stop7: p.Stop7}.EnvOverride(os.Getenv)
	if err != nil {
		return st, err
	}
	res := plan.Plan(r, now, k)
	return FromReading(r, res, now), nil
}

// FromReading builds the Status for a reading and its plan.
func FromReading(r calc.Reading, res plan.Result, now time.Time) provider.Status {
	origin := provider.OriginMeasured
	if !r.Live() {
		origin = provider.OriginUnknown // snapshots lag and undercount
	}
	state := provider.StateOK
	switch res.Tier {
	case "LEAN", "SLOW":
		state = provider.StateLean
	case "PAUSE":
		state = provider.StateLimited
	}
	if r.U5 >= 1 || r.U7 >= 1 {
		state = provider.StateLimited
	}
	src := label(r.Src)
	if r.Cached {
		src += fmt.Sprintf(" (cached %s ago)", calc.Dur(now.Sub(r.At)))
	}
	return provider.Status{
		Provider: Name, Kind: provider.KindSubscription, State: state, At: now, Source: src,
		Windows: []provider.Window{
			{Name: "5h", Used: r.U5, ResetAt: r.R5, Origin: origin},
			{Name: "7d", Used: r.U7, ResetAt: r.R7, Origin: origin},
		},
		Summary: res.Line(),
		Extra: map[string]any{"tier": res.Tier, "agents": res.Agents, "effort_shift": res.EffortShift,
			"I": res.I, "P": res.P, "resume_at": res.ResumeAt},
	}
}

func label(src string) string {
	switch {
	case src == source.OAuthSrc:
		return "oauth"
	case src == "live":
		return "probe"
	}
	return src
}
