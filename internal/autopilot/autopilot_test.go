package autopilot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	bconfig "github.com/Szmelc-INC/Agentic-101/internal/budget/config"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
	"github.com/Szmelc-INC/Agentic-101/internal/budget/ui"
)

type fakeUnits struct {
	running []string
	kicked  int
	stopped []string
	jobs    []Job
}

func (f *fakeUnits) Running(context.Context) []string { return f.running }
func (f *fakeUnits) Active(_ context.Context, u string) bool {
	return slices.Contains(f.running, u)
}
func (f *fakeUnits) Spawn(_ context.Context, j Job) error { f.jobs = append(f.jobs, j); return nil }
func (f *fakeUnits) Stop(_ context.Context, u ...string) error {
	f.stopped = append(f.stopped, u...)
	return nil
}
func (f *fakeUnits) Kick(context.Context) error    { f.kicked++; return nil }
func (f *fakeUnits) Disable(context.Context) error { return nil }

type fakeTasks []Task

func (f fakeTasks) List(context.Context) ([]Task, error)                { return f, nil }
func (f fakeTasks) Set(context.Context, string, []string, string) error { return nil }
func (f fakeTasks) LastLog(_ context.Context, id string) string         { return "last log of " + id }

type fakeBudget plan.Result

func (f fakeBudget) Plan(context.Context, bool) (plan.Result, error) { return plan.Result(f), nil }

type silent struct{ err error }

func (s silent) Notify(context.Context, string, string, ...string) error { return s.err }

func engine(t *testing.T, p plan.Result, tasks ...Task) (*Engine, *fakeUnits) {
	t.Helper()
	cfg := DefaultConfig()
	cfg.StateDir, cfg.PromptDir = t.TempDir(), t.TempDir()
	cfg.Limits.RegulateEveryS, cfg.Limits.ReviewEveryS = 0, 0 // bash parity; regulate_test.go turns them on
	u := &fakeUnits{}
	e := &Engine{Cfg: cfg, St: State{Dir: cfg.StateDir, Now: time.Now}, Tasks: fakeTasks(tasks), Budget: fakeBudget(p), Units: u, Notify: silent{}}
	if err := e.St.Init(); err != nil {
		t.Fatal(err)
	}
	return e, u
}

func TestHookPre(t *testing.T) {
	e, _ := engine(t, plan.Result{})
	bash := func(c string) string {
		b, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]string{"command": c}})
		return string(b)
	}
	if e.HookPre("T-0001", strings.NewReader(bash("make"))) != "" {
		t.Fatal("refused without a hold")
	}
	_ = e.St.Touch("hold")
	if e.HookPre("", strings.NewReader(bash("make"))) != "" {
		t.Fatal("refused outside a worker")
	}
	for in, ok := range map[string]bool{
		bash("git commit -m x"):                                 true,
		bash("  cd /tmp/x && git push"):                         true,
		bash("git"):                                             true,
		bash("sz log T-0001 x"):                                 true,
		bash("agentic autopilot wait T-0001 job"):               true,
		bash("agentic status"):                                  false,
		bash("gitk"):                                            false,
		bash("make && git push"):                                false,
		bash("cd x; make && git push"):                          false,
		`{"tool_name":"Read","tool_input":{}}`:                  false,
		`{"tool_name":"Edit","tool_input":{"command":"git x"}}`: false,
		`not json`: false,
	} {
		if got := e.HookPre("T-0001", strings.NewReader(in)) == ""; got != ok {
			t.Errorf("%s: allowed=%v want %v", in, got, ok)
		}
	}
}

func TestPrompts(t *testing.T) {
	c := DefaultConfig()
	c.PromptDir = t.TempDir()
	for _, n := range PromptNames {
		p, err := c.Prompt(n, PromptData{ID: "T-0042", Mode: "ECO", Model: "m", Effort: "low", U5: "0.9", Queue: "T-0001 · P1 · x"})
		if err != nil {
			t.Fatal(err)
		}
		// Every worker that may change things must carry the prohibitions.
		for _, w := range []string{"deleting data", "force-push", "visibility changes", "publishing", "sudo"} {
			if n != RoleRanker && !strings.Contains(p, w) {
				t.Errorf("%s: missing %q", n, w)
			}
		}
		if strings.Contains(p, "{{") {
			t.Errorf("%s: unrendered template", n)
		}
	}
	f := filepath.Join(c.PromptDir, "worker.md")
	_ = os.WriteFile(f, []byte("do {{.ID}} with {{.Self}}\n"), 0o644)
	if p, _ := c.Prompt("worker", PromptData{ID: "T-0042"}); p != "do T-0042 with agentic autopilot" {
		t.Errorf("override: %q", p)
	}
	for _, bad := range []string{"{{.Nope}}", "{{", "\n"} {
		_ = os.WriteFile(f, []byte(bad), 0o644)
		if _, err := c.Prompt("worker", PromptData{ID: "T-0042"}); err == nil {
			t.Errorf("template %q accepted", bad)
		}
	}
}

// A broken prompt override must stop the spawn, not fall back to other rules.
func TestBrokenPromptDoesNotSpawn(t *testing.T) {
	p := at("HIGH", 1, 0.1, 0.5)
	e, u := engine(t, p, task("T-0001", "todo", "P1", "autopilot"))
	_ = e.St.Put("rank.for", time.Now().Unix()+int64(p.M5)*60)
	_ = os.WriteFile(filepath.Join(e.Cfg.PromptDir, "worker.md"), []byte("{{.Nope}}"), 0o644)
	if err := e.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(u.jobs) != 0 || !strings.Contains(strings.Join(e.St.Tail(9), "\n"), "spawn FAILED T-0001") {
		t.Fatalf("jobs %v, log %v", u.jobs, e.St.Tail(9))
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	e, u := engine(t, at("HIGH", 2, 0.1, 0.5), task("T-0001", "todo", "P1", "autopilot"))
	_ = os.Remove(filepath.Join(e.Cfg.StateDir, "runs"))
	var out bytes.Buffer
	e.DryRun(&out)
	if err := e.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	left, _ := os.ReadDir(e.Cfg.StateDir)
	if len(left) != 0 || len(u.jobs) != 0 || !strings.Contains(out.String(), "spawn   ap-ranker") {
		t.Fatalf("files %v jobs %v out:\n%s", left, u.jobs, out.String())
	}
}

func TestTickSkipsWhenLocked(t *testing.T) {
	e, u := engine(t, at("HIGH", 2, 0.1, 0.5), task("T-0001", "todo", "P1", "autopilot"))
	release, ok, err := e.St.lock("lock", false)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := e.Tick(context.Background()); err != nil || len(u.jobs) != 0 {
		t.Fatalf("%v %v", err, u.jobs)
	}
	release()
	if err := e.Tick(context.Background()); err != nil || len(u.jobs) != 1 {
		t.Fatalf("%v %v", err, u.jobs)
	}
}

func TestSwitches(t *testing.T) {
	ctx := context.Background()
	e, u := engine(t, at("HIGH", 2, 0.1, 0.5), task("T-0001", "todo", "P1", "autopilot"), task("T-0002", "doing", "P1", "autopilot"))
	u.running = []string{"ap-t-0002.service", "job.service"}
	check := func(err error, bad bool) {
		t.Helper()
		if (err != nil) != bad {
			t.Fatalf("err = %v, want error %v", err, bad)
		}
	}
	check(e.SetMode("eco"), false)
	check(e.SetMode("fast"), true)
	check(e.SetMax(3), false)
	check(e.SetMax(-1), true)
	check(e.Escalate("T-0001", "xhigh", "why"), false)
	check(e.Escalate("T-0001", "max", ""), true)
	check(e.Escalate("../x", "low", ""), true)
	_, err := e.Park(ctx, "T-0001", "nope")
	check(err, true)
	_, err = e.Park(ctx, "T-0001", "job")
	check(err, false)
	check(e.StopWorker(ctx, "T-0001"), true)
	check(e.StopWorker(ctx, "T-0002"), false)
	check(e.St.SetScore("T-0001", Score{V: 5, I: 4, C: 1, R: 1}, "a\tb"), false)
	check(e.St.SetScore("T-0001", Score{V: 5, I: 5, C: 1, R: 1}, "again"), false)
	check(e.St.SetScore("T-0002", Score{V: 1, I: 1, C: 1, R: 1}, ""), false)
	check(e.St.SetScore("T-0001", Score{V: 6, I: 4, C: 1, R: 1}, ""), true)
	if s := e.St.scores(); len(s) != 2 || s["T-0001"].I != 5 {
		t.Fatalf("scores %+v", s)
	}
	if e.Mode() != "ECO" || e.MaxWorkers() != 3 || !slices.Equal(u.stopped, []string{"ap-t-0002.service"}) {
		t.Fatalf("mode %s max %d stopped %v", e.Mode(), e.MaxWorkers(), u.stopped)
	}
	check(e.Pause(), false)
	v := e.Look(ctx, 3)
	if v.State != "paused" || len(v.Queue) != 1 || v.Queue[0].WaitsFor != "job.service" || len(v.Log) != 3 {
		t.Fatalf("view %+v", v)
	}
	check(e.Resume(ctx), false)
	if v = e.Look(ctx, 0); v.State != "on" || u.kicked != 1 {
		t.Fatalf("state %s kicked %d", v.State, u.kicked)
	}
	ui.DisableColor()
	out := Render(ui.New(bconfig.Default().Colors), e.Cfg, v, 5)
	for _, w := range []string{"autopilot", "T-0002", "last log of T-0002", "waits for job.service", "timer off", "spawn stop 88%", "hold 98.5%"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in:\n%s", w, out)
		}
	}
}

func TestConfig(t *testing.T) {
	clean(t, t.TempDir())
	f := filepath.Join(t.TempDir(), "autopilot.json")
	c, err := LoadConfig(f)
	if err != nil || c.Limits != DefaultConfig().Limits {
		t.Fatalf("missing file: %v", err)
	}
	_ = os.WriteFile(f, []byte(`{"state_dir": "~/s", "limits": {"ratio": 0.1, "ratio_until": "2027-01-03"}}`), 0o644)
	t.Setenv("AP_HOLD5", "0.9")
	c, err = LoadConfig(f)
	if err != nil || c.StateDir != home()+"/s" || c.Limits.Hold5 != 0.9 || c.Limits.Spawn5 != 0.88 {
		t.Fatalf("%v %+v", err, c)
	}
	day := time.Date(2027, 1, 2, 23, 59, 0, 0, time.Local)
	if got := c.BudgetEnv(day); got[0] != "BP_RATIO=0.1" {
		t.Errorf("before the end date: %v", got)
	}
	if got := c.BudgetEnv(day.Add(time.Minute)); strings.Contains(strings.Join(got, " "), "RATIO") {
		t.Errorf("ratio after its end date: %v", got)
	}
	for _, bad := range []string{`{`, `{"mode": "x"}`, `{"limits": {"kill5": 0.5}}`, `{"limits": {"ratio_until": "soon"}}`, `{"limits": {"kill7": 2}}`, `{"self": ""}`} {
		_ = os.WriteFile(f, []byte(bad), 0o644)
		if _, err := LoadConfig(f); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestSpawnKeepsDollarsLiteral(t *testing.T) {
	dir := t.TempDir()
	clean(t, dir)
	_ = os.WriteFile(filepath.Join(dir, "agentic"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", dir)
	argv, err := Systemd{Cfg: DefaultConfig(), Now: time.Now}.spawnArgs(Job{ID: "T-0001", Unit: "ap-t-0001", Prompt: "costs $HOME"})
	if err != nil || !slices.Contains(argv, "costs $$HOME") || !slices.Contains(argv, "ExecStopPost="+dir+"/agentic autopilot ended T-0001") {
		t.Fatalf("%v %q", err, argv)
	}
}

func TestNotifyFailureIsLogged(t *testing.T) {
	e, _ := engine(t, plan.Result{})
	e.Notify = silent{errors.New("webhook down")}
	_ = e.St.Put("fastfail", 1)
	_ = e.St.Put("runs/T-0001.start", time.Now().Unix())
	if err := e.Ended(context.Background(), "T-0001", "exit-code"); err != nil {
		t.Fatal(err)
	}
	if l := strings.Join(e.St.Tail(5), "\n"); !e.St.Has("stopped") || !strings.Contains(l, "notify FAILED (autopilot stopped") {
		t.Fatalf("log:\n%s", l)
	}
}
