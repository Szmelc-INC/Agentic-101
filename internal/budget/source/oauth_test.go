package source

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func usageFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "oauth-usage.json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeCreds(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), ".credentials.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseUsageFixture(t *testing.T) {
	r, err := ParseUsage(usageFixture(t), now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Src != OAuthSrc || !r.Live() {
		t.Fatalf("src %q live %v", r.Src, r.Live())
	}
	if !near(r.U5, 0.011) || !near(r.U7, 0.208) {
		t.Fatalf("u5 %v u7 %v (want precise/100)", r.U5, r.U7)
	}
	if want := time.Date(2026, 12, 25, 19, 50, 0, 0, time.UTC); !r.R5.Equal(want) {
		t.Fatalf("r5 %v", r.R5)
	}
}

func TestParseUsageCases(t *testing.T) {
	cases := []struct {
		name, body string
		ok         bool
		u5         float64
	}{
		{"rounded only", `{"five_hour":{"utilization":3,"resets_at":"2026-12-25T19:50:00Z"},"seven_day":{"utilization":20,"resets_at":"2026-12-27T03:00:00Z"}}`, true, 0.03},
		{"5h not started", `{"five_hour":{"utilization":0,"resets_at":null},"seven_day":{"utilization":20,"resets_at":"2026-12-27T03:00:00Z"}}`, true, 0},
		{"5h null", `{"five_hour":null,"seven_day":{"utilization":20,"resets_at":"2026-12-27T03:00:00Z"}}`, false, 0},
		{"no utilization", `{"five_hour":{"resets_at":"2026-12-25T19:50:00Z"},"seven_day":{"utilization":20,"resets_at":"2026-12-27T03:00:00Z"}}`, false, 0},
		{"bad time", `{"five_hour":{"utilization":1,"resets_at":"soon"},"seven_day":{"utilization":20,"resets_at":"2026-12-27T03:00:00Z"}}`, false, 0},
		{"not json", `<html>`, false, 0},
	}
	for _, c := range cases {
		r, err := ParseUsage([]byte(c.body), now)
		if (err == nil) != c.ok {
			t.Errorf("%s: err %v", c.name, err)
			continue
		}
		if c.ok && !near(r.U5, c.u5) {
			t.Errorf("%s: u5 %v", c.name, r.U5)
		}
		if c.name == "5h not started" && !r.R5.Equal(now.Add(5*time.Hour)) {
			t.Errorf("%s: r5 %v", c.name, r.R5)
		}
	}
}

func TestOAuthRead(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "Bearer tok-123" || r.Header.Get("anthropic-beta") != OAuthBeta {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write(usageFixture(t))
	}))
	defer srv.Close()
	exp := now.Add(time.Hour).UnixMilli()
	creds := writeCreds(t, `{"claudeAiOauth":{"accessToken":"tok-123","refreshToken":"rt","expiresAt":`+itoa(exp)+`}}`)
	cache := filepath.Join(t.TempDir(), "oauth.json")
	o := &OAuthSource{Creds: creds, URL: srv.URL, Cache: cache, TTL: time.Minute}
	r, err := o.Read(context.Background(), now, false)
	if err != nil || r.Cached || !near(r.U7, 0.208) {
		t.Fatalf("read: %+v %v", r, err)
	}
	r, err = o.Read(context.Background(), now.Add(10*time.Second), false)
	if err != nil || !r.Cached || r.Src != OAuthSrc || hits.Load() != 1 {
		t.Fatalf("cached: %+v %v hits %d", r, err, hits.Load())
	}
	b, _ := os.ReadFile(cache)
	if strings.Contains(string(b), "tok-123") {
		t.Fatal("token leaked into cache")
	}
	if _, err := o.Read(context.Background(), now, true); err != nil || hits.Load() != 2 {
		t.Fatalf("fresh: %v hits %d", err, hits.Load())
	}
}

func TestOAuthErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(strings.Repeat("x", 500)))
	}))
	defer srv.Close()
	good := `{"claudeAiOauth":{"accessToken":"tok-123","expiresAt":` + itoa(now.Add(time.Hour).UnixMilli()) + `}}`
	cases := []struct{ name, creds, want string }{
		{"missing file", "", "credentials"},
		{"no token", `{"other":{}}`, "no OAuth access token"},
		{"expired", `{"claudeAiOauth":{"accessToken":"tok-123","expiresAt":` + itoa(now.Add(-time.Minute).UnixMilli()) + `}}`, "expired"},
		{"http 429", good, "HTTP 429"},
	}
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "missing.json")
		if c.creds != "" {
			path = writeCreds(t, c.creds)
		}
		o := &OAuthSource{Creds: path, URL: srv.URL}
		_, err := o.Read(context.Background(), now, false)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v", c.name, err)
			continue
		}
		if strings.Contains(err.Error(), "tok-123") || len(err.Error()) > 260 {
			t.Errorf("%s: error leaks token or is too long: %d", c.name, len(err.Error()))
		}
	}
}

func itoa(n int64) string    { return strconv.FormatInt(n, 10) }
func near(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }
