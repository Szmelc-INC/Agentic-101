// Package ollama probes a local Ollama server: installed models
// (/api/tags) and loaded models (/api/ps). No key, no cost, no limits.
package ollama

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
	"github.com/Szmelc-INC/Agentic-101/internal/provider/httpx"
)

// Name is the registry name.
const Name = "ollama"

// DefaultHost is used when $OLLAMA_HOST is unset.
const DefaultHost = "http://127.0.0.1:11434"

func init() { provider.Register(Name, func() provider.Source { return New() }) }

// Source probes one Ollama server.
type Source struct {
	BaseURL string              // "" = $OLLAMA_HOST or DefaultHost
	Client  *http.Client        // nil = default (8 s timeout)
	Getenv  func(string) string // nil = os.Getenv
	Now     func() time.Time    // nil = time.Now
}

// New returns the default Source.
func New() *Source { return &Source{} }

// Name implements provider.Source.
func (s *Source) Name() string { return Name }

// Kind returns the provider kind.
func (s *Source) Kind() string { return provider.KindLocal }

// KeyEnv lists the env vars holding a key (none: local).
func (s *Source) KeyEnv() []string { return nil }

// Host resolves the base URL: $OLLAMA_HOST may be "host:port", "host" or a URL;
// 0.0.0.0 (a bind address) is mapped to loopback.
func Host(env string) string {
	h := strings.TrimSpace(env)
	if h == "" {
		return DefaultHost
	}
	if !strings.Contains(h, "://") {
		h = "http://" + h
	}
	h = strings.TrimRight(h, "/")
	h = strings.Replace(h, "//0.0.0.0", "//127.0.0.1", 1)
	rest := h[strings.Index(h, "://")+3:]
	if !strings.Contains(rest, ":") && !strings.Contains(rest, "/") {
		h += ":11434"
	}
	return h
}

type tags struct {
	Models []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	} `json:"models"`
}

type ps struct {
	Models []struct {
		Name     string `json:"name"`
		SizeVRAM int64  `json:"size_vram"`
	} `json:"models"`
}

// Probe implements provider.Source.
func (s *Source) Probe(ctx context.Context) (provider.Status, error) {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	getenv := s.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	base := s.BaseURL
	if base == "" {
		base = Host(getenv("OLLAMA_HOST"))
	}
	base = strings.TrimRight(base, "/")
	st := provider.Status{Provider: Name, Kind: provider.KindLocal, State: provider.StateUnknown,
		Windows: []provider.Window{}, Source: "local " + base, At: now}

	r, err := httpx.Get(ctx, s.Client, base+"/api/tags", nil, "")
	if err != nil {
		st.State = provider.StateDown
		st.Summary = "not reachable (" + err.Error() + ")"
		// a refused connection just means "not running": health, not an error
		if httpx.IsRefused(err) || strings.Contains(err.Error(), "connection refused") {
			st.Summary = "not running"
			return st, nil
		}
		return st, err
	}
	if r.Status != http.StatusOK {
		st.State = provider.StateDown
		st.Err = httpx.HTTPError(r, "")
		st.Summary = "unexpected reply"
		return st, fmt.Errorf("%s", st.Err)
	}
	var t tags
	if err := json.Unmarshal(r.Body, &t); err != nil {
		st.State = provider.StateDown
		st.Err = "bad /api/tags reply"
		return st, fmt.Errorf("%s", st.Err)
	}
	var loaded []string
	if pr, err := httpx.Get(ctx, s.Client, base+"/api/ps", nil, ""); err == nil && pr.Status == http.StatusOK {
		var p ps
		if json.Unmarshal(pr.Body, &p) == nil {
			for _, m := range p.Models {
				loaded = append(loaded, m.Name)
			}
		}
	}
	st.State = provider.StateOK
	st.Summary = fmt.Sprintf("%d models installed, %d loaded", len(t.Models), len(loaded))
	if len(loaded) > 0 {
		st.Summary += " (" + strings.Join(loaded, ", ") + ")"
	}
	names := make([]string, 0, len(t.Models))
	for _, m := range t.Models {
		names = append(names, m.Name)
	}
	st.Extra = map[string]any{"installed": names, "loaded": loaded}
	return st, nil
}
