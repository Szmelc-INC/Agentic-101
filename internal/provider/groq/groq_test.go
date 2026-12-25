package groq

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

const secret = "gsk_TESTSECRET123"

var now = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func src(url, key string) *Source {
	return &Source{BaseURL: url, Now: func() time.Time { return now },
		Getenv: func(k string) string {
			if k == KeyVar {
				return key
			}
			return ""
		}}
}

func TestHeadersBecomeMeasuredWindows(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/openai/v1/models" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Errorf("bad request %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		w.Header().Set("x-ratelimit-limit-requests", "1000")
		w.Header().Set("x-ratelimit-remaining-requests", "900")
		w.Header().Set("x-ratelimit-reset-requests", "1h")
		w.Header().Set("x-ratelimit-limit-tokens", "6000")
		w.Header().Set("x-ratelimit-remaining-tokens", "5400")
		w.Header().Set("x-ratelimit-reset-tokens", "6s")
		w.Write([]byte(`{"data":[{"id":"a"},{"id":"b"}]}`))
	}))
	defer srv.Close()
	st, err := src(srv.URL, secret).Probe(context.Background())
	if err != nil || st.State != provider.StateOK || len(st.Windows) != 2 {
		t.Fatalf("%+v %v", st, err)
	}
	if st.Windows[0].Origin != provider.OriginMeasured || st.Windows[0].Used < 0.099 || st.Windows[0].Used > 0.101 {
		t.Errorf("%+v", st.Windows[0])
	}
	if !st.Windows[0].ResetAt.Equal(now.Add(time.Hour)) || st.Summary != "2 models" {
		t.Errorf("%+v", st)
	}
}

func TestNoHeadersFallsBackToDocumented(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"data":[]}`)) }))
	defer srv.Close()
	st, err := src(srv.URL, secret).Probe(context.Background())
	if err != nil || st.State != provider.StateOK || len(st.Windows) == 0 || st.Windows[0].Origin != provider.OriginDocumented {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestMissingKeyIsUnknownNoError(t *testing.T) {
	st, err := src("http://127.0.0.1:1", "").Probe(context.Background())
	if err != nil || st.State != provider.StateUnknown || st.Summary != "no key ($GROQ_API_KEY)" || st.Err != "" {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestRateLimited429(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "42")
		w.WriteHeader(429)
		w.Write([]byte(`{"error":{"message":"Rate limit reached for model"}}`))
	}))
	defer srv.Close()
	st, err := src(srv.URL, secret).Probe(context.Background())
	if err != nil || st.State != provider.StateLimited {
		t.Fatalf("%+v %v", st, err)
	}
	if !st.Windows[0].ResetAt.Equal(now.Add(42*time.Second)) || !strings.Contains(st.Err, "Rate limit reached") {
		t.Errorf("%+v", st)
	}
}

func TestUnauthorizedNeverLeaksKeyAndTruncates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		w.Write([]byte(`bad key ` + secret + ` ` + strings.Repeat("z", 1000)))
	}))
	defer srv.Close()
	st, err := src(srv.URL, secret).Probe(context.Background())
	if err == nil || st.State != provider.StateDown {
		t.Fatalf("%+v %v", st, err)
	}
	for _, s := range []string{st.Err, err.Error(), st.Summary} {
		if strings.Contains(s, secret) {
			t.Errorf("leaked key: %s", s)
		}
	}
	if len(st.Err) > 300 {
		t.Errorf("not truncated: %d", len(st.Err))
	}
}

func TestUnreachableErrorHasNoURL(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	st, err := src(url, secret).Probe(context.Background())
	if err == nil || st.State != provider.StateDown || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("%+v %v", st, err)
	}
}
