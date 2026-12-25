package source

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
)

var now = time.Unix(1798208000, 0)

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "probe-stream.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseFixture(t *testing.T) {
	r, err := Parse(strings.NewReader(string(fixture(t))), now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Src != "live" || !r.Live() || r.U5 != 0.57 || r.U7 != 0.2 ||
		r.R5.Unix() != 1798210200 || r.R7.Unix() != 1798340400 || !r.At.Equal(now) {
		t.Errorf("bad reading: %+v", r)
	}
}

func TestParseNoEvent(t *testing.T) {
	cases := map[string]string{
		"empty":       "",
		"no event":    `{"type":"result","subtype":"success"}`,
		"half window": `{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":0.1,"resetsAt":1}}}}`,
		"garbage":     "{{{\nnope",
	}
	for name, in := range cases {
		if _, err := Parse(strings.NewReader(in), now); !errors.Is(err, ErrNoEvent) {
			t.Errorf("%s: err = %v, want ErrNoEvent", name, err)
		}
	}
}

func TestProbeCacheAndArgs(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "sub", "probe.json")
	calls := 0
	p := &ProbeSource{Cmd: "claude", Dir: "/tmp", Cache: cache, TTL: 300 * time.Second,
		Run: func(_ context.Context, dir, name string, args ...string) ([]byte, error) {
			calls++
			if name != "claude" || dir != "/tmp" || strings.Join(args, " ") != strings.Join(ProbeArgs, " ") {
				t.Errorf("unexpected command %s %v in %s", name, args, dir)
			}
			return fixture(t), nil
		}}
	if _, err := p.Read(context.Background(), now, false); err != nil {
		t.Fatal(err)
	}
	r, err := p.Read(context.Background(), now.Add(2*time.Minute), false)
	if err != nil || calls != 1 || !r.Cached || r.U5 != 0.57 || r.Src != "live" {
		t.Fatalf("cache miss: calls=%d r=%+v err=%v", calls, r, err)
	}
	if _, err := p.Read(context.Background(), now.Add(6*time.Minute), false); err != nil || calls != 2 {
		t.Fatalf("expired cache not refreshed: calls=%d", calls)
	}
	if _, err := p.Read(context.Background(), now.Add(7*time.Minute), true); err != nil || calls != 3 {
		t.Fatalf("--fresh ignored: calls=%d", calls)
	}
	if m, _ := filepath.Glob(filepath.Join(filepath.Dir(cache), ".probe-*")); len(m) != 0 {
		t.Errorf("temp files left: %v", m)
	}
}

func TestFallback(t *testing.T) {
	bad := Func{N: Probe, F: func(context.Context, time.Time, bool) (calc.Reading, error) {
		return calc.Reading{}, errors.New("offline")
	}}
	good := Func{N: Snapshots, F: func(context.Context, time.Time, bool) (calc.Reading, error) {
		return calc.Reading{Src: "snapshots"}, nil
	}}
	f := &Fallback{Primary: bad, Secondary: good}
	r, err := f.Read(context.Background(), now, false)
	if err != nil || r.Src != "snapshots" || f.Err == nil {
		t.Fatalf("fallback: %+v %v %v", r, err, f.Err)
	}
}

func TestSnapshotSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snapshots.jsonl")
	line := `{"ts":1798207900,"h5":null,"h5_reset":null,"d7":8.0,"d7_reset":1798340400}` + "\n"
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &SnapshotSource{Path: path, Params: calc.DefaultParams()}
	r, err := s.Read(context.Background(), now, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Live() || r.U7 != 0.08 || r.U5 != 0 || !r.R5.Equal(now.Add(5*time.Hour)) || r.R7.Unix() != 1798340400 {
		t.Errorf("bad snapshot reading: %+v", r)
	}
}
