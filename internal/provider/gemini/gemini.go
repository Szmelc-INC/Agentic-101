// Package gemini probes the Gemini API (Google AI Studio keys). The probe is
// GET /v1beta/models?pageSize=1 with the x-goog-api-key header: it lists models
// and spends no generation quota. The API documents no rate-limit headers, so
// limits are the documented per-model free-tier buckets; a 429 body is read for
// its RetryInfo (retryDelay) and QuotaFailure (quotaId) details, which give the
// real reset and bucket.
package gemini

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
	"github.com/Szmelc-INC/Agentic-101/internal/provider/httpx"
)

// Name is the registry name.
const Name = "gemini"

// KeyVars are the env vars checked for a key, in order.
var KeyVars = []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}

// DefaultBase is the API root.
const DefaultBase = "https://generativelanguage.googleapis.com"

func init() { provider.Register(Name, func() provider.Source { return New() }) }

// Source probes Gemini.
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
func (s *Source) KeyEnv() []string { return KeyVars }

// Documented is the built-in table. Gemini free-tier quotas are per model
// bucket (requests per minute, tokens per minute, requests per day) and change
// between models and releases; the exact numbers are on the AI Studio rate
// limit page and in 429 details, so none are hard-coded here.
func (s *Source) Documented() []provider.Window {
	return []provider.Window{
		{Name: "minute", Used: -1, Origin: provider.OriginDocumented, Note: "requests and tokens per minute, per model bucket (see AI Studio rate limits)"},
		{Name: "day", Used: -1, Origin: provider.OriginDocumented, Note: "requests/day per model bucket (resets at midnight Pacific time; see AI Studio rate limits)"},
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
	key := ""
	for _, v := range KeyVars {
		if k := strings.TrimSpace(getenv(v)); k != "" {
			key = k
			break
		}
	}
	doc := s.Documented()
	if key == "" {
		return httpx.KeyStatus(Name, provider.KindAPI, KeyVars[0], doc, now), nil
	}
	base := s.BaseURL
	if base == "" {
		base = DefaultBase
	}
	st := provider.Status{Provider: Name, Kind: provider.KindAPI, State: provider.StateUnknown, At: now,
		Windows: doc, Source: "documented (no rate-limit headers)"}
	r, err := httpx.Get(ctx, s.Client, strings.TrimRight(base, "/")+"/v1beta/models?pageSize=1",
		map[string]string{"x-goog-api-key": key}, key)
	if err != nil {
		st.State = provider.StateDown
		st.Summary = "unreachable"
		st.Err = err.Error()
		return st, err
	}
	if ws := httpx.RateHeaders(r.Header, now); len(ws) > 0 {
		st.Windows, st.Source = ws, "x-ratelimit headers"
	}
	if r.Status == http.StatusTooManyRequests {
		return s.limited(st, r, key, now), nil
	}
	if r.Status < 200 || r.Status > 299 {
		return httpx.Classify(st, r, key, now)
	}
	st.State = provider.StateOK
	st.Summary = "key valid (models list)"
	return st, nil
}

// limited reads RetryInfo/QuotaFailure out of a Google RPC error body.
func (s *Source) limited(st provider.Status, r httpx.Resp, key string, now time.Time) provider.Status {
	st, _ = httpx.Classify(st, r, key, now)
	var body struct {
		Error struct {
			Details []struct {
				Type       string `json:"@type"`
				RetryDelay string `json:"retryDelay"`
				Violations []struct {
					QuotaID     string `json:"quotaId"`
					QuotaMetric string `json:"quotaMetric"`
				} `json:"violations"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(r.Body, &body) != nil {
		return st
	}
	var reset time.Time
	bucket, name := "", "minute"
	for _, d := range body.Error.Details {
		if dur, ok := httpx.ParseDur(d.RetryDelay); ok && d.RetryDelay != "" {
			reset = now.Add(dur)
		}
		for _, v := range d.Violations {
			if bucket == "" {
				bucket = v.QuotaID
			}
			if strings.Contains(v.QuotaID, "PerDay") {
				name = "day"
			}
		}
	}
	w := provider.Window{Name: name, Used: 1, ResetAt: reset, Origin: provider.OriginMeasured, Note: "429"}
	if bucket != "" {
		w.Note = "429 " + httpx.Trunc(bucket, 60)
		st.Err = "rate limited (bucket " + httpx.Trunc(bucket, 60) + ")"
	}
	st.Windows = []provider.Window{w}
	st.Source = "429 details"
	return st
}
