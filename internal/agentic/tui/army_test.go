package tui

import (
	"os"
	"strings"
	"testing"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
	"github.com/Szmelc-INC/Agentic-101/internal/session"
)

// TestMain points the ARMY screen's ledger at a temp dir for every test in
// the package (each fresh Report is merged into the ledger).
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "agentic-tui-*")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_DATA_HOME", dir)
	os.Setenv("XDG_STATE_HOME", dir) // no autopilot of the developer's machine
	os.Setenv("AGENTIC_AUTOPILOT_CONFIG", dir+"/none.json")
	os.Setenv("HOME", dir)       // the Profiles tab reads harness config under HOME
	os.Setenv("PATH", dir)       // ... and detects harnesses by binary
	os.Unsetenv("CENTRALA_ROOT") // the Centrala tab must see the empty temp HOME, not a live workspace root
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func TestArmyScreen(t *testing.T) {
	r := fixture(t)
	for i := range r.Providers[0].Windows {
		r.Providers[0].Windows[i].Origin = provider.OriginMeasured
	}
	r.Sessions[0].Tasks = append(r.Sessions[0].Tasks, session.Task{ID: "D", Task: "after C", Deps: "C", Status: session.Todo},
		session.Task{ID: "E", Task: "free", Deps: "-", Status: session.Todo})
	m := newModel(t, r)
	m = send(t, m, typ("5")...)
	v := view(m)
	want(t, v, "ARMY", "PROVIDER", "claude", "5h / 7d", "78/31", "gemini", "down", "gemini: boom 429",
		"queue", "running", "agent-docs")
	if !strings.Contains(v, "waiting") || strings.Contains(v, "Not built yet") {
		t.Errorf("placeholder still shown:\n%s", v)
	}
	b, err := os.ReadFile(os.Getenv("XDG_DATA_HOME") + "/agentic/ledger.json")
	if err != nil || !strings.Contains(string(b), "gemini") {
		t.Errorf("ledger not written to the temp data dir: %v", err)
	}
}
