package openrouter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

var now = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func src(url, key string) *Source {
	return &Source{BaseURL: url, Now: func() time.Time { return now }, Getenv: func(string) string { return key }}
}

func TestKeyUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/key" || r.Header.Get("Authorization") != "Bearer sk-or-x" {
			t.Errorf("bad request")
		}
		w.Write([]byte(`{"data":{"is_free_tier":true,"limit":10,"limit_remaining":2.5,"limit_reset":"weekly",
		 "free_model_daily_requests":{"used":45,"limit":50},"effective_budget":{"resets_at":"2026-12-28T00:00:00.000Z"}}}`))
	}))
	defer srv.Close()
	st, err := src(srv.URL, "sk-or-x").Probe(context.Background())
	if err != nil || len(st.Windows) != 2 {
		t.Fatalf("%+v %v", st, err)
	}
	if st.Windows[0].Used != 0.9 || st.Windows[0].Name != "day" || !st.Windows[0].ResetAt.Equal(time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("%+v", st.Windows[0])
	}
	if st.Windows[1].Name != "weekly" || st.Windows[1].Used != 0.75 || st.Windows[1].ResetAt.IsZero() {
		t.Errorf("%+v", st.Windows[1])
	}
	if st.State != provider.StateLean {
		t.Errorf("state %s", st.State)
	}
}

func TestMissingKeyAnd401And429(t *testing.T) {
	st, err := src("http://127.0.0.1:1", "").Probe(context.Background())
	if err != nil || st.State != provider.StateUnknown || st.Summary != "no key ($OPENROUTER_API_KEY)" {
		t.Fatalf("%+v %v", st, err)
	}
	for code, want := range map[int]string{401: provider.StateDown, 429: provider.StateLimited} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(code)
			w.Write([]byte(strings.Repeat("e", 500)))
		}))
		st, _ := src(srv.URL, "k").Probe(context.Background())
		srv.Close()
		if st.State != want || len(st.Err) > 300 {
			t.Errorf("%d: %+v", code, st)
		}
	}
}
