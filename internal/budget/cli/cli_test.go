package cli

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/route"
)

// testEnv isolates HOME/XDG so no real cache, config or snapshots are used,
// and injects a fake probe runner (no network, no claude binary).
func testEnv(t *testing.T, src string, out []byte, runErr error) (*env, *int) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "BP_CACHE_S", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(k, filepath.Join(dir, strings.ToLower(k)))
	}
	t.Setenv("BP_CACHE_S", "")
	calls := 0
	e := &env{src: src, noColor: true, run: func(context.Context, string, string, ...string) ([]byte, error) {
		calls++
		return out, runErr
	}}
	if err := e.load(); err != nil {
		t.Fatal(err)
	}
	return e, &calls
}

func fixture(t *testing.T) []byte {
	b, err := os.ReadFile("../source/testdata/probe-stream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestStatusProbeOverlay(t *testing.T) {
	e, calls := testEnv(t, "auto", fixture(t), nil)
	now := time.Unix(1798208000, 0)
	st, _, err := e.status(now)
	if err != nil {
		t.Fatal(err)
	}
	if st.Source != "probe" || st.D7 != 20 || st.H5 != 57 || st.D7Reset.Unix() != 1798340400 || *calls != 1 {
		t.Fatalf("overlay: source=%q d7=%v h5=%v calls=%d", st.Source, st.D7, st.H5, *calls)
	}
	st, _, _ = e.status(now.Add(time.Minute))
	if !strings.HasPrefix(st.Source, "probe (cached") || *calls != 1 {
		t.Errorf("cache not used: %q calls=%d", st.Source, *calls)
	}
}

func TestStatusAutoFallsBack(t *testing.T) {
	e, _ := testEnv(t, "auto", nil, errors.New("offline"))
	st, _, err := e.status(time.Now())
	if err != nil || st.Source != "snapshots (live sources failed)" {
		t.Fatalf("fallback: %q %v", st.Source, err)
	}
	e, _ = testEnv(t, "probe", nil, errors.New("offline"))
	if _, _, err := e.status(time.Now()); err == nil {
		t.Error("--source probe must fail when the probe fails")
	}
}

func TestSnapshotsSourceNeverProbes(t *testing.T) {
	e, calls := testEnv(t, "snapshots", fixture(t), nil)
	st, _, _ := e.status(time.Now())
	if *calls != 0 || st.Source != "snapshots" {
		t.Errorf("snapshots source probed: calls=%d source=%q", *calls, st.Source)
	}
}

func TestAutoPrefersOAuth(t *testing.T) {
	e, calls := testEnv(t, "auto", fixture(t), nil)
	body, err := os.ReadFile("../source/testdata/oauth-usage.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(body) }))
	defer srv.Close()
	e.usageURL = srv.URL
	now := time.Unix(1798208000, 0)
	creds := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), ".credentials.json")
	_ = os.MkdirAll(filepath.Dir(creds), 0o700)
	exp := now.Add(time.Hour).UnixMilli()
	if err := os.WriteFile(creds, []byte(`{"claudeAiOauth":{"accessToken":"t","expiresAt":`+strconv.FormatInt(exp, 10)+`}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _, err := e.status(now)
	if err != nil || st.Source != "oauth" || st.D7 != 20.8 || *calls != 0 {
		t.Fatalf("oauth: source=%q d7=%v calls=%d err=%v", st.Source, st.D7, *calls, err)
	}
	r, err := e.source().Read(context.Background(), now, false)
	if err != nil || !r.Live() || *calls != 0 {
		t.Fatalf("plan source: %+v %v calls=%d", r, err, *calls)
	}
}

func TestFreeNeverProbes(t *testing.T) {
	e, calls := testEnv(t, "free", fixture(t), nil)
	st, _, err := e.status(time.Now())
	if err != nil || *calls != 0 || st.Source != "snapshots (live sources failed)" {
		t.Fatalf("free: source=%q calls=%d err=%v", st.Source, *calls, err)
	}
	if _, err := e.source().Read(context.Background(), time.Now(), false); *calls != 0 {
		t.Fatalf("free source probed (err %v)", err)
	}
}

func TestRouteReadsOnce(t *testing.T) {
	e, calls := testEnv(t, "probe", fixture(t), nil)
	e.fresh = true
	out, err := e.route(time.Now(), plan.Defaults(), "", 0)
	if err != nil || *calls != 1 {
		t.Fatalf("route: err=%v probe calls=%d (want 1)", err, *calls)
	}
	if len(out.Routes) != len(route.Jobs) || out.Hint != nil || out.Level == "" {
		t.Fatalf("table: %+v", out)
	}
	for _, h := range out.Routes {
		if h.Job == "private" && h.Target() != "private" {
			t.Errorf("private left the machine: %+v", h)
		}
	}
	if s := routeText(out); !strings.HasPrefix(s, out.Level+" · plan "+out.Tier) {
		t.Errorf("text header: %q", s)
	}
}

func TestRouteJobSnapshots(t *testing.T) {
	e, calls := testEnv(t, "snapshots", fixture(t), nil)
	out, err := e.route(time.Now(), plan.Defaults(), "bulk", 0)
	if err != nil || *calls != 0 || out.Hint == nil || out.Eco != "UNKNOWN" {
		t.Fatalf("snapshots route: %+v err=%v calls=%d", out, err, *calls)
	}
	if s := routeText(out); strings.Count(s, "\n") != 1 || !strings.HasPrefix(s, out.Hint.Target()+" ") {
		t.Errorf("one-line form: %q", s)
	}
}
