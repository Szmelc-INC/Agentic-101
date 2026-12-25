package gemini

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

const secret = "AIzaTESTSECRET123"

var now = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func src(url string, env map[string]string) *Source {
	return &Source{BaseURL: url, Now: func() time.Time { return now }, Getenv: func(k string) string { return env[k] }}
}

func TestOKUsesHeaderNotQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/models" || r.URL.RawQuery != "pageSize=1" || r.Header.Get("x-goog-api-key") != secret {
			t.Errorf("bad request %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		w.Write([]byte(`{"models":[]}`))
	}))
	defer srv.Close()
	st, err := src(srv.URL, map[string]string{"GOOGLE_API_KEY": secret}).Probe(context.Background())
	if err != nil || st.State != provider.StateOK || st.Windows[0].Origin != provider.OriginDocumented {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestMissingKey(t *testing.T) {
	st, err := src("http://127.0.0.1:1", nil).Probe(context.Background())
	if err != nil || st.State != provider.StateUnknown || st.Summary != "no key ($GEMINI_API_KEY)" || st.Err != "" {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestQuota429ReadsRetryInfo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
		w.Write([]byte(`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","details":[
		 {"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"quotaId":"GenerateRequestsPerDayPerProjectPerModel-FreeTier","quotaMetric":"m"}]},
		 {"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"34s"}]}}`))
	}))
	defer srv.Close()
	st, err := src(srv.URL, map[string]string{"GEMINI_API_KEY": secret}).Probe(context.Background())
	if err != nil || st.State != provider.StateLimited || len(st.Windows) != 1 {
		t.Fatalf("%+v %v", st, err)
	}
	w := st.Windows[0]
	if w.Name != "day" || w.Used != 1 || !w.ResetAt.Equal(now.Add(34*time.Second)) || w.Origin != provider.OriginMeasured {
		t.Errorf("%+v", w)
	}
	if !strings.Contains(st.Err, "GenerateRequestsPerDay") {
		t.Errorf("err %q", st.Err)
	}
}

func TestInvalidKey400(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		w.Write([]byte(`{"error":{"message":"API key not valid ` + secret + `"}}`))
	}))
	defer srv.Close()
	st, err := src(srv.URL, map[string]string{"GEMINI_API_KEY": secret}).Probe(context.Background())
	if err == nil || st.State != provider.StateDown || strings.Contains(st.Err+err.Error(), secret) {
		t.Fatalf("%+v %v", st, err)
	}
}
