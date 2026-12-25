package ollama

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

func TestProbeOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			w.Write([]byte(`{"models":[{"name":"a:1"},{"name":"b:2"},{"name":"c:3"}]}`))
		case "/api/ps":
			w.Write([]byte(`{"models":[{"name":"a:1","size_vram":1}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	st, err := (&Source{BaseURL: srv.URL}).Probe(context.Background())
	if err != nil || st.State != provider.StateOK || st.Kind != provider.KindLocal {
		t.Fatalf("%+v %v", st, err)
	}
	if st.Summary != "3 models installed, 1 loaded (a:1)" || st.Windows == nil {
		t.Errorf("%q %v", st.Summary, st.Windows)
	}
}

func TestConnectionRefusedIsDownNotError(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close() // closed port
	st, err := (&Source{BaseURL: "http://" + addr}).Probe(context.Background())
	if err != nil || st.State != provider.StateDown || st.Summary != "not running" || st.Err != "" {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestServerErrorIsDownWithError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	st, err := (&Source{BaseURL: srv.URL}).Probe(context.Background())
	if err == nil || st.State != provider.StateDown || st.Err == "" {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestHostEnv(t *testing.T) {
	for in, want := range map[string]string{
		"": DefaultHost, "127.0.0.1:9": "http://127.0.0.1:9", "0.0.0.0:11434": "http://127.0.0.1:11434",
		"box": "http://box:11434", "https://x.y:1/": "https://x.y:1",
	} {
		if got := Host(in); got != want {
			t.Errorf("%q: %s want %s", in, got, want)
		}
	}
	st, _ := (&Source{Getenv: func(string) string { return "127.0.0.1:1" }}).Probe(context.Background())
	if st.State != provider.StateDown {
		t.Errorf("%+v", st)
	}
}
