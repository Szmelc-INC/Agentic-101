package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

type fake struct{}

func (fake) Name() string { return "fake" }
func (fake) Probe(context.Context) (provider.Status, error) {
	return provider.Status{Kind: provider.KindLocal, State: provider.StateOK, Summary: "all good",
		Windows: []provider.Window{{Name: "day", Used: 0.25, Origin: provider.OriginMeasured}}}, nil
}

func init() { provider.Register("fake", func() provider.Source { return fake{} }) }

func board(t *testing.T) string {
	root := t.TempDir()
	d := filepath.Join(root, ".sessions", "20261225-1445-demo")
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "TASKS.md"), []byte("# TASKS - demo\nbudget: x\n\n| id | task | status |\n|---|---|---|\n| 1 | a | doing |\n| 2 | b | todo |\n| 3 | c | todo |\n"), 0o644)
	return root
}

func run(t *testing.T, args ...string) string {
	t.Helper()
	t.Setenv("NO_COLOR", "1")
	var out, errw bytes.Buffer
	root := NewRoot(&out, &errw)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		t.Fatalf("%v: %v %s", args, err, errw.String())
	}
	return out.String()
}

func TestStatusJSON(t *testing.T) {
	root := board(t)
	var r state.Report
	if err := json.Unmarshal([]byte(run(t, "status", "--json", "-p", "fake", "--root", root)), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Providers) != 1 || r.Providers[0].Provider != "fake" || r.Providers[0].Windows[0].Used != 0.25 {
		t.Fatalf("providers: %+v", r.Providers)
	}
	if len(r.Sessions) != 1 || r.Sessions[0].State != "doing" || r.Sessions[0].Counts["todo"] != 2 || r.Sessions[0].Slug != "demo" {
		t.Fatalf("sessions: %+v", r.Sessions)
	}
}

func TestStatusText(t *testing.T) {
	out := run(t, "status", "-p", "fake", "--root", board(t), "--no-color")
	for _, want := range []string{"Providers", "fake", "ok", "day", "25%", "all good", "Sessions (1)", "20261225-1445-demo", "doing"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestStatusUnknownProviderAndNoSessions(t *testing.T) {
	out := run(t, "status", "-p", "nope", "--root", t.TempDir(), "--no-color")
	if !strings.Contains(out, "not registered") || !strings.Contains(out, "none under") {
		t.Fatalf("%s", out)
	}
}

func TestDur(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0m", 90 * time.Minute: "1h30m", 50 * time.Hour: "2d2h", -time.Hour: "0m"} {
		if got := dur(d); got != want {
			t.Errorf("%v: %s want %s", d, got, want)
		}
	}
}
