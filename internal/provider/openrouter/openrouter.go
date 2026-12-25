// Package openrouter probes OpenRouter with GET /api/v1/key, which returns the
// key's credit limit and usage plus the free-model daily request counter.
// It is free and spends no tokens.
package openrouter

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
const Name = "openrouter"

// KeyVar is the env var holding the API key.
const KeyVar = "OPENROUTER_API_KEY"

// DefaultBase is the API root.
const DefaultBase = "https://openrouter.ai"

func init() { provider.Register(Name, func() provider.Source { return New() }) }

// Source probes OpenRouter.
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

// Documented: free models are capped per UTC day (the live counter is in
// /api/v1/key); paid credits have a per-key USD limit if one is set.
func (s *Source) Documented() []provider.Window {
	return []provider.Window{
		{Name: "day", Used: -1, Origin: provider.OriginDocumented, Note: "free-model requests per UTC day (counter in GET /api/v1/key)"},
	}
}

type keyReply struct {
	Data struct {
		Limit          *float64 `json:"limit"`
		LimitReset     *string  `json:"limit_reset"`
		LimitRemaining *float64 `json:"limit_remaining"`
		IsFreeTier     bool     `json:"is_free_tier"`
		Free           *struct {
			Used  float64 `json:"used"`
			Limit float64 `json:"limit"`
		} `json:"free_model_daily_requests"`
		Effective *struct {
			ResetsAt *string `json:"resets_at"`
		} `json:"effective_budget"`
	} `json:"data"`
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
	st := provider.Status{Provider: Name, Kind: provider.KindAPI, State: provider.StateUnknown, At: now,
		Windows: s.Documented(), Source: "documented"}
	r, err := httpx.Get(ctx, s.Client, strings.TrimRight(base, "/")+"/api/v1/key",
		map[string]string{"Authorization": "Bearer " + key}, key)
	if err != nil {
		st.State = provider.StateDown
		st.Summary = "unreachable"
		st.Err = err.Error()
		return st, err
	}
	if r.Status < 200 || r.Status > 299 {
		return httpx.Classify(st, r, key, now)
	}
	var k keyReply
	if err := json.Unmarshal(r.Body, &k); err != nil {
		st.State, st.Err = provider.StateDown, "bad /api/v1/key reply"
		return st, fmt.Errorf("%s", st.Err)
	}
	st.State, st.Source, st.Windows = provider.StateOK, "GET /api/v1/key", nil
	d := k.Data
	if d.Free != nil && d.Free.Limit > 0 {
		w := provider.Window{Name: "day", Used: clamp(d.Free.Used / d.Free.Limit), ResetAt: httpx.NextUTCMidnight(now),
			Origin: provider.OriginMeasured, Note: fmt.Sprintf("free-model requests: %.0f of %.0f used", d.Free.Used, d.Free.Limit)}
		st.Windows = append(st.Windows, w)
	}
	if d.Limit != nil && *d.Limit > 0 && d.LimitRemaining != nil {
		name := "credit"
		if d.LimitReset != nil && *d.LimitReset != "" {
			name = *d.LimitReset
		}
		w := provider.Window{Name: name, Used: clamp(1 - *d.LimitRemaining / *d.Limit), Origin: provider.OriginMeasured,
			Note: fmt.Sprintf("USD: %.2f of %.2f left", *d.LimitRemaining, *d.Limit)}
		if d.Effective != nil && d.Effective.ResetsAt != nil {
			if t, err := time.Parse(time.RFC3339, *d.Effective.ResetsAt); err == nil {
				w.ResetAt = t
			}
		}
		st.Windows = append(st.Windows, w)
	}
	if st.Windows == nil {
		st.Windows = []provider.Window{}
	}
	for _, w := range st.Windows {
		if w.Used >= 1 {
			st.State = provider.StateLimited
		} else if w.Used >= 0.9 && st.State == provider.StateOK {
			st.State = provider.StateLean
		}
	}
	tier := "paid"
	if d.IsFreeTier {
		tier = "free tier"
	}
	st.Summary = tier
	return st, nil
}

func clamp(f float64) float64 {
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}
