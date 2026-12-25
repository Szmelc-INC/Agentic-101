package httpx

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestParseDur(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"2m59.56s": 2*time.Minute + 59560*time.Millisecond, "7.66s": 7660 * time.Millisecond,
		"30": 30 * time.Second, "1d2h": 26 * time.Hour, "": -1, "abc": -1, "-5s": -1,
	} {
		d, ok := ParseDur(in)
		if want < 0 {
			if ok {
				t.Errorf("%q should fail, got %v", in, d)
			}
			continue
		}
		if !ok || d != want {
			t.Errorf("%q = %v,%v want %v", in, d, ok, want)
		}
	}
}

func TestRateHeaders(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	h := http.Header{}
	h.Set("x-ratelimit-limit-requests", "14400")
	h.Set("x-ratelimit-remaining-requests", "14040")
	h.Set("x-ratelimit-reset-requests", "2m0s")
	h.Set("x-ratelimit-limit-tokens", "18000")
	h.Set("x-ratelimit-remaining-tokens", "0")
	h.Set("x-ratelimit-reset-tokens", "7.5s")
	ws := RateHeaders(h, now)
	if len(ws) != 2 || ws[0].Name != "day" || ws[1].Name != "minute" {
		t.Fatalf("%+v", ws)
	}
	if u := ws[0].Used; u < 0.0249 || u > 0.0251 {
		t.Errorf("used %v", ws[0].Used)
	}
	if !ws[0].ResetAt.Equal(now.Add(2*time.Minute)) || ws[1].Used != 1 || ws[0].Origin != "measured" {
		t.Errorf("%+v", ws)
	}
	if got := RateHeaders(http.Header{}, now); len(got) != 0 {
		t.Errorf("no headers: %+v", got)
	}
	h.Set("x-ratelimit-remaining-tokens", "garbage")
	if got := RateHeaders(h, now); len(got) != 1 {
		t.Errorf("bad number must be skipped: %+v", got)
	}
}

func TestRetryAfterTruncRedact(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	h := http.Header{}
	h.Set("Retry-After", "17")
	if got := RetryAfter(h, now); !got.Equal(now.Add(17 * time.Second)) {
		t.Errorf("%v", got)
	}
	h.Set("Retry-After", "Fri, 25 Dec 2026 13:00:00 GMT")
	if got := RetryAfter(h, now); !got.Equal(now.Add(time.Hour)) {
		t.Errorf("%v", got)
	}
	if !RetryAfter(http.Header{}, now).IsZero() {
		t.Error("empty")
	}
	if s := Trunc(strings.Repeat("x", 500), 200); len([]rune(s)) != 203 {
		t.Errorf("len %d", len(s))
	}
	if got := Redact("bad key sekret here", "sekret"); strings.Contains(got, "sekret") {
		t.Error(got)
	}
	if got := NextUTCMidnight(now); !got.Equal(time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)) {
		t.Error(got)
	}
}
