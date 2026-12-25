package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/army"
	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

// armyFake is registered only in tests: no network.
type armyFake struct{ name string }

func (f armyFake) Name() string { return f.name }
func (f armyFake) Probe(context.Context) (provider.Status, error) {
	if f.name == "armybad" {
		return provider.Status{Kind: provider.KindAPI, State: provider.StateLimited, Err: "429 bucket flash",
			Windows: []provider.Window{{Name: "day", Used: 1, Origin: provider.OriginMeasured, ResetAt: time.Now().Add(2 * time.Hour)}}}, nil
	}
	return provider.Status{Kind: provider.KindAPI, State: provider.StateOK, Source: "test",
		Windows: []provider.Window{{Name: "5h", Used: 0.78, Origin: provider.OriginMeasured}, {Name: "7d", Used: 0.31, Origin: provider.OriginMeasured}}}, nil
}
func (f armyFake) Documented() []provider.Window {
	return []provider.Window{{Name: "day", Used: -1, Origin: provider.OriginDocumented, Note: "doc note"}}
}

func init() {
	provider.Register("armyok", func() provider.Source { return armyFake{"armyok"} })
	provider.Register("armybad", func() provider.Source { return armyFake{"armybad"} })
}

func TestArmyStatusJSONAndLedger(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := board(t)
	var r armyReport
	if err := json.Unmarshal([]byte(run(t, "army", "status", "--json", "-p", "armyok,armybad", "--root", root)), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Providers) != 2 || r.Providers[0].Provider != "armyok" || r.Providers[0].Windows[0].Used != 0.78 {
		t.Fatalf("%+v", r.Providers)
	}
	if r.Queue.Waiting != 2 || r.Queue.Running != 1 {
		t.Errorf("queue %+v", r.Queue)
	}
	if r.LastError == nil || r.LastError.Provider != "armybad" || r.LastError.Error != "429 bucket flash" {
		t.Errorf("last error %+v", r.LastError)
	}
	l, err := army.Store{}.Load()
	if err != nil || l.Providers["armyok"].Status.State != provider.StateOK || len(l.Providers["armybad"].Measured) != 1 {
		t.Fatalf("ledger %+v %v", l, err)
	}
	if _, err := filepath.Abs(army.LedgerPath()); err != nil || !strings.HasSuffix(army.LedgerPath(), "agentic/ledger.json") {
		t.Error(army.LedgerPath())
	}
}

func TestArmyStatusText(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	out := run(t, "army", "status", "-p", "armyok,armybad", "--root", board(t), "--no-color")
	for _, want := range []string{"PROVIDER", "armyok", "5h / 7d", "78/31", "limited", "queue: 2 waiting  running: 1  last error: armybad: 429 bucket flash"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestArmyLimitsHealthQueueAndProvider(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := board(t)
	run(t, "army", "status", "-p", "armyok,armybad", "--root", root)

	var lim limitsOut
	if err := json.Unmarshal([]byte(run(t, "army", "limits", "--json", "-p", "armyok")), &lim); err != nil {
		t.Fatal(err)
	}
	if len(lim.Ledger) != 2 || lim.Ledger[0].Provider != "armyok" || len(lim.Documented["armyok"]) != 1 {
		t.Errorf("%+v", lim)
	}

	var h []army.Health
	if err := json.Unmarshal([]byte(run(t, "army", "health", "--json", "-p", "armybad")), &h); err != nil {
		t.Fatal(err)
	}
	if len(h) != 1 || h[0].State != provider.StateLimited || h[0].LastError != "429 bucket flash" {
		t.Errorf("%+v", h)
	}

	var q army.Queue
	if err := json.Unmarshal([]byte(run(t, "army", "queue", "--json", "--root", root)), &q); err != nil || len(q.Waiting) != 2 {
		t.Errorf("%+v %v", q, err)
	}
	if out := run(t, "army", "queue", "--root", root, "--no-color"); !strings.Contains(out, "Waiting (2)") {
		t.Error(out)
	}

	if out := run(t, "provider", "list", "--no-color"); !strings.Contains(out, "armyok") || !strings.Contains(out, "ollama") {
		t.Error(out)
	}
	if out := run(t, "provider", "probe", "armybad", "--no-color"); !strings.Contains(out, "limited") || !strings.Contains(out, "429 bucket flash") {
		t.Error(out)
	}
	if out := run(t, "provider", "limits", "armyok", "--no-color"); !strings.Contains(out, "doc note") {
		t.Error(out)
	}
}

func TestArmyWatchJSONLines(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	out := run(t, "army", "watch", "--json", "-p", "armyok", "--root", board(t), "--count", "1")
	var r armyReport
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &r); err != nil || len(r.Providers) != 1 {
		t.Fatalf("%v %q", err, out)
	}
}
