package army

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
	"github.com/Szmelc-INC/Agentic-101/internal/session"
)

var t0 = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func store(t *testing.T) Store {
	return Store{Path: filepath.Join(t.TempDir(), "agentic", "ledger.json"), Now: func() time.Time { return t0 }}
}

func TestLedgerMergeKeepsMeasuredAndLastError(t *testing.T) {
	s := store(t)
	meas := provider.Window{Name: "day", Used: 0.5, Origin: provider.OriginMeasured}
	if _, err := s.Update([]provider.Status{
		{Provider: "a", State: provider.StateOK, Windows: []provider.Window{meas}, At: t0},
		{Provider: "b", State: provider.StateDown, Err: "boom", At: t0},
	}); err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return t0.Add(time.Hour) }
	l, err := s.Update([]provider.Status{
		{Provider: "a", State: provider.StateUnknown, Summary: "no key", Windows: []provider.Window{{Name: "day", Used: -1, Origin: provider.OriginDocumented}}},
		{Provider: "b", State: provider.StateOK},
		{Provider: ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	a, b := l.Providers["a"], l.Providers["b"]
	if a.Status.State != provider.StateUnknown || len(a.Measured) != 1 || a.Measured[0].Used != 0.5 || !a.MeasuredAt.Equal(t0) {
		t.Errorf("a: %+v", a)
	}
	if b.Status.State != provider.StateOK || b.LastError != "boom" || !b.ErrorAt.Equal(t0) {
		t.Errorf("b: %+v", b)
	}
	if len(l.Providers) != 2 {
		t.Errorf("empty provider stored: %v", l.Names())
	}
	got, err := s.Load()
	if err != nil || got.Providers["b"].LastError != "boom" {
		t.Fatalf("reload: %+v %v", got, err)
	}
	if le := got.LastError(); le.Provider != "b" || le.Error != "boom" {
		t.Errorf("%+v", le)
	}
}

func TestLedgerAtomicNoTempLeftAndConcurrent(t *testing.T) {
	s := store(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Update([]provider.Status{{Provider: "p", State: provider.StateOK, At: t0}})
		}()
	}
	wg.Wait()
	if _, err := s.Load(); err != nil {
		t.Fatalf("ledger unreadable after concurrent writes: %v", err)
	}
	ents, _ := os.ReadDir(filepath.Dir(s.Path))
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("temp file left: %s", e.Name())
		}
	}
}

func TestCorruptLedgerIsKept(t *testing.T) {
	s := store(t)
	os.MkdirAll(filepath.Dir(s.Path), 0o755)
	os.WriteFile(s.Path, []byte("{not json"), 0o644)
	if _, err := s.Load(); err == nil {
		t.Fatal("expected error")
	}
	l, err := s.Update([]provider.Status{{Provider: "x", State: provider.StateOK}})
	if err != nil || len(l.Providers) != 1 {
		t.Fatalf("%v %+v", err, l)
	}
	if b, _ := os.ReadFile(s.Path + ".bad"); string(b) != "{not json" {
		t.Error("corrupt ledger not preserved")
	}
}

func TestLoadMissing(t *testing.T) {
	l, err := store(t).Load()
	if err != nil || len(l.Providers) != 0 {
		t.Fatalf("%+v %v", l, err)
	}
}

func TestHealth(t *testing.T) {
	s := store(t)
	l, _ := s.Update([]provider.Status{{Provider: "a", Kind: "api", State: provider.StateLimited, Err: "429", At: t0}})
	h := l.Health(t0.Add(90*time.Second), "a", "z")
	if len(h) != 2 || h[0].Provider != "a" || h[0].AgeSec != 90 || h[0].LastError != "429" || h[1].State != provider.StateUnknown || h[1].AgeSec != -1 {
		t.Errorf("%+v", h)
	}
}

func TestDataDir(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "/x/data")
	if DataDir() != "/x/data/agentic" || LedgerPath() != "/x/data/agentic/ledger.json" {
		t.Error(DataDir())
	}
}

func TestQueueFromFixtureBoard(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, ".sessions", "20261225-1558-demo")
	os.MkdirAll(d, 0o755)
	board := `# TASKS
budget: x

| id | task | runner | model | effort | deps | status | log |
|---|---|---|---|---|---|---|---|
| A | done thing | main | opus | high | - | done | |
| B | doing by agent | agent | sonnet | low | A | doing | |
| C | doing by main | main | opus | low | - | doing | |
| D | ready | agent | sonnet | low | A | todo | |
| E | ready no deps | agent | sonnet | low | - | todo | |
| F | gated | agent | sonnet | low | A, B | todo | |
| G | gated missing | agent | sonnet | low | ZZ | todo | |
| H | dropped dep | agent | sonnet | low | I | todo | |
| I | dropped | main | - | - | - | dropped | |
| J | blocked | agent | sonnet | low | - | blocked | |
`
	os.WriteFile(filepath.Join(d, "TASKS.md"), []byte(board), 0o644)
	q, err := DeriveQueue(root)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(it []Item) string {
		var s []string
		for _, x := range it {
			s = append(s, x.ID)
		}
		return strings.Join(s, ",")
	}
	if ids(q.Waiting) != "D,E" || ids(q.Running) != "B" || ids(q.Gated) != "F,G,H" {
		t.Errorf("waiting=%s running=%s gated=%s", ids(q.Waiting), ids(q.Running), ids(q.Gated))
	}
	if q.Waiting[0].Session != "20261225-1558-demo" {
		t.Errorf("%+v", q.Waiting[0])
	}
	empty, err := DeriveQueue(t.TempDir())
	if err != nil || empty.Waiting == nil || len(empty.Waiting)+len(empty.Running) != 0 {
		t.Errorf("%+v %v", empty, err)
	}
	_ = session.Todo
}
