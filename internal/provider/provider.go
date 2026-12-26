// Package provider is the contract every limit/health source of `agentic`
// implements (Claude subscription, API providers, local models, web chats).
//
// Adding a provider = one package implementing Source plus one Register call
// in its init(); nothing else changes. The CLI, TUI and ARMY dashboard only
// see Status values.
package provider

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Kinds of providers.
const (
	KindSubscription = "subscription" // e.g. Claude Pro/Max: rolling windows
	KindAPI          = "api"          // keyed HTTP API with quotas
	KindLocal        = "local"        // local model server
	KindWeb          = "web"          // web chat driven by a browser
)

// States a provider can be in.
const (
	StateOK      = "ok"      // usable
	StateLean    = "lean"    // usable, run lean (near a limit)
	StateLimited = "limited" // a limit is reached; wait for ResetAt
	StateDown    = "down"    // unreachable / failing
	StateUnknown = "unknown" // no data
)

// Origins of limit numbers.
const (
	OriginMeasured   = "measured"   // read live from the provider
	OriginEstimated  = "estimated"  // computed from local logs; may miss usage from elsewhere
	OriginDocumented = "documented" // from published limits, not measured
	OriginUnknown    = "unknown"
)

// Window is one usage window or quota bucket.
type Window struct {
	Name    string    `json:"name"`              // "5h", "7d", "day", "minute", bucket name
	Used    float64   `json:"used"`              // fraction 0..1 (-1 = unknown)
	ResetAt time.Time `json:"reset_at,omitzero"` // zero = unknown / none
	Origin  string    `json:"origin"`            // measured | estimated | documented | unknown
	Note    string    `json:"note,omitempty"`    // e.g. "requests", "tokens"
}

// Status is one provider's reading at At.
type Status struct {
	Provider string         `json:"provider"`          // registry name, e.g. "claude"
	Kind     string         `json:"kind"`              // Kind* constant
	State    string         `json:"state"`             // State* constant
	Windows  []Window       `json:"windows"`           // may be empty
	Source   string         `json:"source,omitempty"`  // where numbers came from, e.g. "oauth (cached 20s ago)"
	Summary  string         `json:"summary,omitempty"` // one human line
	Extra    map[string]any `json:"extra,omitempty"`   // provider-specific (claude: tier, agents, effort_shift)
	At       time.Time      `json:"at"`
	Err      string         `json:"error,omitempty"`
}

// Source reads one provider. Probe must honor ctx and should be cheap
// (cache where a reading costs anything).
type Source interface {
	Name() string
	Probe(ctx context.Context) (Status, error)
}

var (
	mu       sync.Mutex
	registry = map[string]func() Source{}
)

// Register adds a provider factory under name (call from init()).
func Register(name string, f func() Source) {
	mu.Lock()
	defer mu.Unlock()
	registry[name] = f
}

// Names lists registered providers, sorted.
func Names() []string {
	mu.Lock()
	defer mu.Unlock()
	out := make([]string, 0, len(registry))
	for n := range registry {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Get returns a new Source for name, or nil.
func Get(name string) Source {
	mu.Lock()
	f := registry[name]
	mu.Unlock()
	if f == nil {
		return nil
	}
	return f()
}

// ProbeAll probes every named provider (all when names is empty) in
// parallel. A failing probe yields a Status with State down and Err set, so
// the result always has one entry per name, in name order.
func ProbeAll(ctx context.Context, names ...string) []Status {
	if len(names) == 0 {
		names = Names()
	}
	out := make([]Status, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			src := Get(n)
			if src == nil {
				out[i] = Status{Provider: n, State: StateUnknown, Err: "not registered", At: time.Now()}
				return
			}
			st, err := src.Probe(ctx)
			if st.Provider == "" {
				st.Provider = n
			}
			if st.At.IsZero() {
				st.At = time.Now()
			}
			if err != nil {
				st.Err = err.Error()
				if st.State == "" || st.State == StateOK {
					st.State = StateDown
				}
			}
			out[i] = st
		}()
	}
	wg.Wait()
	return out
}
