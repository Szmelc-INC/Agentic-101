// Package groq probes the Groq API. The probe is GET /openai/v1/models: no
// generation tokens are spent. Groq documents x-ratelimit-* response headers
// (limit/remaining/reset for requests per day and tokens per minute) and
// Retry-After on 429; when the models endpoint carries the headers they become
// measured windows, otherwise the documented ones are shown.
package groq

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
const Name = "groq"

// KeyVar is the env var holding the API key.
const KeyVar = "GROQ_API_KEY"

// DefaultBase is the API root.
const DefaultBase = "https://api.groq.com"

func init() { provider.Register(Name, func() provider.Source { return New() }) }

// Source probes Groq.
type Source struct {
	BaseURL string
	Client  *http.Client
	Getenv  func(string) string
	Now     func() time.Time
}

// New returns the default Source.
func New() *Source { return &Source{} }

// Name implements provider.Source.
func (s *Source) Name() string { return Name }

// Kind returns the provider kind.
func (s *Source) Kind() string { return provider.KindAPI }

// KeyEnv lists the env vars holding the key.
func (s *Source) KeyEnv() []string { return []string{KeyVar} }

// Documented is the built-in table: Groq's free plan limits are per model
// (requests per day, requests and tokens per minute); the live numbers come
// from the x-ratelimit-* headers or the console limits page.
func (s *Source) Documented() []provider.Window {
	return []provider.Window{
		{Name: "day", Used: -1, Origin: provider.OriginDocumented, Note: "requests/day per model (free plan: roughly 1,000-14,400; see console limits)"},
		{Name: "minute", Used: -1, Origin: provider.OriginDocumented, Note: "tokens/minute per model (free plan: roughly 6,000-30,000)"},
	}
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
	key := strings.TrimSpace(getenv(KeyVar))
	if key == "" {
		return httpx.KeyStatus(Name, provider.KindAPI, KeyVar, s.Documented(), now), nil
	}
	base := s.BaseURL
	if base == "" {
		base = DefaultBase
	}
	st := provider.Status{Provider: Name, Kind: provider.KindAPI, State: provider.StateUnknown, At: now}
	r, err := httpx.Get(ctx, s.Client, strings.TrimRight(base, "/")+"/openai/v1/models",
		map[string]string{"Authorization": "Bearer " + key}, key)
	if err != nil {
		st.State = provider.StateDown
		st.Windows = s.Documented()
		st.Source = "documented"
		st.Summary = "unreachable"
		st.Err = err.Error()
		return st, err
	}
	ws := httpx.RateHeaders(r.Header, now)
	if len(ws) > 0 {
		st.Windows, st.Source = ws, "x-ratelimit headers"
	} else {
		st.Windows, st.Source = s.Documented(), "documented (no rate-limit headers)"
	}
	if r.Status < 200 || r.Status > 299 {
		return httpx.Classify(st, r, key, now)
	}
	st.State = provider.StateOK
	var m struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(r.Body, &m) == nil {
		st.Summary = fmt.Sprintf("%d models", len(m.Data))
	}
	for _, w := range ws {
		if w.Used >= 1 {
			st.State = provider.StateLimited
		} else if w.Used >= 0.9 && st.State == provider.StateOK {
			st.State = provider.StateLean
		}
	}
	return st, nil
}
