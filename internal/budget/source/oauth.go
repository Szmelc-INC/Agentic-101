package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
)

// UsageURL is the Claude subscription usage endpoint.
const UsageURL = "https://api.anthropic.com/api/oauth/usage"

// OAuthBeta is the beta header the endpoint requires.
const OAuthBeta = "oauth-2025-04-20"

// OAuthSrc marks readings from the usage endpoint. It starts with "live", so
// calc.Reading.Live() treats it like the probe.
const OAuthSrc = "live-oauth"

// CredentialsPath is the Claude Code credentials file:
// $CLAUDE_CONFIG_DIR/.credentials.json, else ~/.claude/.credentials.json.
func CredentialsPath() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, ".credentials.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", ".credentials.json")
}

// OAuthSource reads both windows from the usage endpoint. It never writes
// the credentials file and never uses the refresh token.
type OAuthSource struct {
	Creds   string        // credentials file ("" = CredentialsPath())
	URL     string        // endpoint ("" = UsageURL; tests point it elsewhere)
	Cache   string        // cache file ("" = no cache)
	TTL     time.Duration // cache lifetime
	Timeout time.Duration // request timeout (default 10s)
	Client  *http.Client  // nil = http.DefaultClient
}

// Name implements Source.
func (o *OAuthSource) Name() string { return OAuth }

type credentials struct {
	OAuth *struct {
		AccessToken string `json:"accessToken"`
		ExpiresAt   int64  `json:"expiresAt"` // unix ms
	} `json:"claudeAiOauth"`
}

// ErrNoToken means the credentials file has no usable access token.
var ErrNoToken = errors.New("no OAuth access token")

// token returns the access token, or an error when missing or expired.
func (o *OAuthSource) token(now time.Time) (string, error) {
	path := o.Creds
	if path == "" {
		path = CredentialsPath()
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("credentials: %w", err)
	}
	var c credentials
	if err := json.Unmarshal(b, &c); err != nil {
		return "", fmt.Errorf("credentials: not JSON")
	}
	if c.OAuth == nil || c.OAuth.AccessToken == "" {
		return "", ErrNoToken
	}
	if c.OAuth.ExpiresAt > 0 && now.UnixMilli() >= c.OAuth.ExpiresAt {
		return "", errors.New("OAuth access token expired (not refreshed by design)")
	}
	return c.OAuth.AccessToken, nil
}

// Read implements Source.
func (o *OAuthSource) Read(ctx context.Context, now time.Time, fresh bool) (calc.Reading, error) {
	if !fresh && o.Cache != "" && o.TTL > 0 {
		if r, ok := readCache(o.Cache, o.TTL, now, OAuthSrc); ok {
			return r, nil
		}
	}
	tok, err := o.token(now)
	if err != nil {
		return calc.Reading{}, err
	}
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	url := o.URL
	if url == "" {
		url = UsageURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return calc.Reading{}, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("anthropic-beta", OAuthBeta)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "claude-budget")
	client := o.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		// *url.Error carries only method + URL, never headers.
		return calc.Reading{}, fmt.Errorf("usage endpoint: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return calc.Reading{}, fmt.Errorf("usage endpoint: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return calc.Reading{}, fmt.Errorf("usage endpoint: HTTP %d %s", resp.StatusCode, msg)
	}
	r, err := ParseUsage(body, now)
	if err != nil {
		return r, err
	}
	if o.Cache != "" {
		_ = writeCache(o.Cache, r)
	}
	return r, nil
}

type usageWindow struct {
	Utilization        *float64 `json:"utilization"`
	UtilizationPrecise *float64 `json:"utilization_precise"`
	ResetsAt           *string  `json:"resets_at"`
}

// ErrNoWindows means the usage response lacked a usable window.
var ErrNoWindows = errors.New("usage response has no five_hour/seven_day window")

// ParseUsage reads the endpoint's JSON. Utilization is in percent there
// (utilization_precise preferred, utilization is rounded up); Reading wants
// 0..1. A missing window is an error (auto falls through); a window with no
// resets_at has not started yet, so its reset is now+length.
func ParseUsage(b []byte, now time.Time) (calc.Reading, error) {
	var u struct {
		FiveHour *usageWindow `json:"five_hour"`
		SevenDay *usageWindow `json:"seven_day"`
	}
	if err := json.Unmarshal(b, &u); err != nil {
		return calc.Reading{}, fmt.Errorf("usage response: %w", err)
	}
	u5, r5, ok5 := u.FiveHour.parse(now, 5*time.Hour)
	u7, r7, ok7 := u.SevenDay.parse(now, 7*24*time.Hour)
	if !ok5 || !ok7 {
		return calc.Reading{}, ErrNoWindows
	}
	return calc.Reading{Src: OAuthSrc, At: now, U5: u5, R5: r5, U7: u7, R7: r7}, nil
}

func (w *usageWindow) parse(now time.Time, length time.Duration) (float64, time.Time, bool) {
	if w == nil {
		return 0, time.Time{}, false
	}
	t := now.Add(length)
	if w.ResetsAt != nil {
		var err error
		if t, err = time.Parse(time.RFC3339, *w.ResetsAt); err != nil {
			return 0, time.Time{}, false
		}
	}
	switch {
	case w.UtilizationPrecise != nil:
		return *w.UtilizationPrecise / 100, t, true
	case w.Utilization != nil:
		return *w.Utilization / 100, t, true
	}
	return 0, time.Time{}, false
}
