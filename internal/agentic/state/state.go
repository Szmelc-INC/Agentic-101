// Package state gathers everything `agentic status` and the TUI show: one
// Report built from the provider registry and the session boards. CLI and
// TUI both render a Report; neither reads sources directly.
package state

import (
	"context"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
	"github.com/Szmelc-INC/Agentic-101/internal/session"
)

// Report is one snapshot of the world.
type Report struct {
	Root      string            `json:"root"`
	At        time.Time         `json:"at"`
	Providers []provider.Status `json:"providers"`
	Sessions  []session.Session `json:"sessions"`
	Errors    []string          `json:"errors,omitempty"`
}

// Options select what Gather reads.
type Options struct {
	Root      string        // project root (session.Root of cwd when empty)
	Providers []string      // provider names (all registered when empty)
	Timeout   time.Duration // provider probe timeout (default 20s)
	Sessions  int           // max sessions (0 = all)
}

// Gather builds a Report. Provider failures land in their Status (State
// down, Err set); a session read failure lands in Report.Errors.
func Gather(ctx context.Context, o Options) Report {
	if o.Root == "" {
		o.Root = session.Root(".")
	}
	if o.Timeout <= 0 {
		o.Timeout = 20 * time.Second
	}
	r := Report{Root: o.Root, At: time.Now()}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(ctx, o.Timeout)
		defer cancel()
		r.Providers = provider.ProbeAll(ctx, o.Providers...)
	}()
	ss, err := session.List(o.Root)
	if err != nil {
		r.Errors = append(r.Errors, "sessions: "+err.Error())
	}
	if o.Sessions > 0 && len(ss) > o.Sessions {
		ss = ss[:o.Sessions]
	}
	r.Sessions = ss
	if r.Sessions == nil {
		r.Sessions = []session.Session{}
	}
	<-done
	return r
}
