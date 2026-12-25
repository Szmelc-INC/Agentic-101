// Package httpx holds the small HTTP helpers shared by the API-key and local
// providers: a bounded GET, error sanitising (no secrets, short bodies) and
// rate-limit header parsing.
package httpx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

// Timeout is the default per-probe HTTP timeout.
const Timeout = 8 * time.Second

// MaxBody caps how much of a response body is read.
const MaxBody = 1 << 20

// Resp is a completed HTTP response with its (capped) body.
type Resp struct {
	Status int
	Header http.Header
	Body   []byte
}

// Client returns c, or a client with the default timeout.
func Client(c *http.Client) *http.Client {
	if c != nil {
		return c
	}
	return &http.Client{Timeout: Timeout}
}

// Get performs GET base+path with headers. secret (may be "") is removed from
// any returned error text. The returned error never contains the request URL.
func Get(ctx context.Context, c *http.Client, rawURL string, headers map[string]string, secret string) (Resp, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Resp{}, errors.New("bad request URL")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := Client(c).Do(req)
	if err != nil {
		return Resp{}, errors.New(Redact(NetError(err), secret))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody))
	if err != nil {
		return Resp{}, errors.New(Redact(NetError(err), secret))
	}
	return Resp{Status: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

// IsRefused reports a connection-refused / no-such-host style failure.
func IsRefused(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	return strings.Contains(err.Error(), "connection refused")
}

// NetError turns a transport error into a short URL-free sentence.
func NetError(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	return err.Error()
}

// Redact removes secret from s.
func Redact(s, secret string) string {
	if secret == "" {
		return s
	}
	return strings.ReplaceAll(s, secret, "***")
}

// Trunc shortens s to n runes (adds "...").
func Trunc(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// HTTPError is the one-line description of a failed response: status plus the
// body truncated to 200 chars with secret removed.
func HTTPError(r Resp, secret string) string {
	body := Trunc(Redact(string(r.Body), secret), 200)
	if body == "" {
		return fmt.Sprintf("HTTP %d", r.Status)
	}
	return fmt.Sprintf("HTTP %d: %s", r.Status, body)
}

// RetryAfter reads Retry-After (seconds or an HTTP date) relative to now.
func RetryAfter(h http.Header, now time.Time) time.Time {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return time.Time{}
	}
	if n, err := strconv.ParseFloat(v, 64); err == nil && n >= 0 {
		return now.Add(time.Duration(n * float64(time.Second)))
	}
	if t, err := http.ParseTime(v); err == nil {
		return t
	}
	return time.Time{}
}

// ParseDur parses reset durations such as "2m59.56s", "7.66s", "1d2h" or
// "30" (seconds).
func ParseDur(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		return time.Duration(n * float64(time.Second)), n >= 0
	}
	var d time.Duration
	if i := strings.Index(s, "d"); i > 0 {
		n, err := strconv.ParseFloat(s[:i], 64)
		if err != nil {
			return 0, false
		}
		d += time.Duration(n * 24 * float64(time.Hour))
		s = s[i+1:]
	}
	if s != "" {
		x, err := time.ParseDuration(s)
		if err != nil {
			return 0, false
		}
		d += x
	}
	return d, d >= 0
}

// RateHeaders reads the x-ratelimit-* family Groq documents: limit-requests
// and remaining-requests are per day (RPD), limit-tokens and remaining-tokens
// per minute (TPM). Windows are Origin measured; none = no headers present.
func RateHeaders(h http.Header, now time.Time) []provider.Window {
	var out []provider.Window
	add := func(name, note, lim, rem, reset string) {
		l, err1 := strconv.ParseFloat(strings.TrimSpace(h.Get(lim)), 64)
		r, err2 := strconv.ParseFloat(strings.TrimSpace(h.Get(rem)), 64)
		if err1 != nil || err2 != nil || l <= 0 {
			return
		}
		w := provider.Window{Name: name, Used: clamp01(1 - r/l), Origin: provider.OriginMeasured,
			Note: fmt.Sprintf("%s: %s of %s left", note, trimF(r), trimF(l))}
		if d, ok := ParseDur(h.Get(reset)); ok {
			w.ResetAt = now.Add(d)
		}
		out = append(out, w)
	}
	add("day", "requests", "x-ratelimit-limit-requests", "x-ratelimit-remaining-requests", "x-ratelimit-reset-requests")
	add("minute", "tokens", "x-ratelimit-limit-tokens", "x-ratelimit-remaining-tokens", "x-ratelimit-reset-tokens")
	return out
}

func clamp01(f float64) float64 {
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

func trimF(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// NextUTCMidnight is the next 00:00 UTC after now.
func NextUTCMidnight(now time.Time) time.Time {
	u := now.UTC()
	return time.Date(u.Year(), u.Month(), u.Day()+1, 0, 0, 0, 0, time.UTC)
}

// KeyStatus is the Status for a missing key: unknown, no error.
func KeyStatus(name, kind, envVar string, doc []provider.Window, now time.Time) provider.Status {
	return provider.Status{Provider: name, Kind: kind, State: provider.StateUnknown, Windows: doc,
		Source: "documented", Summary: "no key ($" + envVar + ")", At: now}
}

// Classify maps a non-2xx response to a Status (State + Err, ResetAt from
// Retry-After) and tells whether the probe call itself should return an error.
func Classify(st provider.Status, r Resp, secret string, now time.Time) (provider.Status, error) {
	msg := HTTPError(r, secret)
	switch {
	case r.Status == http.StatusTooManyRequests:
		st.State = provider.StateLimited
		st.Err = "rate limited (" + msg + ")"
		if t := RetryAfter(r.Header, now); !t.IsZero() {
			st.Windows = ensureReset(st.Windows, t)
		}
		return st, nil
	case r.Status == http.StatusUnauthorized || r.Status == http.StatusForbidden || r.Status == http.StatusBadRequest:
		st.State = provider.StateDown
		st.Err = "key rejected (" + msg + ")"
		st.Summary = "key rejected"
		return st, errors.New(st.Err)
	}
	st.State = provider.StateDown
	st.Err = msg
	return st, errors.New(msg)
}

// ensureReset sets ResetAt on every window that has none, or adds one.
func ensureReset(ws []provider.Window, t time.Time) []provider.Window {
	if len(ws) == 0 {
		return []provider.Window{{Name: "minute", Used: 1, ResetAt: t, Origin: provider.OriginMeasured, Note: "Retry-After"}}
	}
	out := append([]provider.Window(nil), ws...)
	for i := range out {
		if out[i].ResetAt.IsZero() {
			out[i].ResetAt = t
		}
	}
	return out
}
