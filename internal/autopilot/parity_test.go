package autopilot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
)

// The engine runs against recording stand-ins for every external program.
// With AUTOPILOT_LEGACY=/path/to/szmelc-autopilot (the bash prototype) and
// AUTOPILOT_LEGACY_CONFIG=/path/to/autopilot.json each scenario also runs the
// prototype in an identical sandbox: commands (with full prompts), state
// files and log must match.

const shim = `#!/bin/bash
me=${0##*/}; d=$SANDBOX
rec() { { printf '%s' "$me"; printf '\x1f%s' "$@"; printf '\x1e'; } >>"$d/calls"; }
case "$me" in
  sz) case "$1" in ls) cat "$d/tasks.json"; exit 0 ;; show) exit 0 ;; esac; rec "$@" ;;
  claude-budget) [ -e "$d/plan-fails" ] && exit 1
    env | grep '^BP_' | sort >"$d/bp-env"; cat "$d/plan.json" ;;
  systemctl) shift; case "$1" in
      list-units) sed 's/$/ loaded active running x/' "$d/running"; exit 0 ;;
      is-active) grep -qxF -- "$3" "$d/running" "$d/jobs"; exit $? ;;
    esac; rec "$@" ;;
  *) rec "$@" ;;
esac
`

type scenario struct {
	name    string
	plan    plan.Result
	src     string
	tasks   []Task
	running []string          // ids of running workers
	jobs    []string          // other active units
	state   map[string]string // file → content; "@-600" = epoch relative to now
	old     []string          // files whose mtime is a day ago
	noPlan  bool
	ended   []string // run `ended ID` with this SERVICE_RESULT instead of tick
	want    []string // substrings of the transcript (calls + state)
	not     []string
}

func task(id, status, prio string, tags string, deps ...string) Task {
	t := Task{ID: id, Kind: "task", Title: "Title of " + id, Status: status, Prio: prio, Tags: strings.Fields(tags), Deps: deps}
	if deps == nil {
		t.Deps = []string{}
	}
	if status == "doing" {
		t.Assignee = "autopilot"
	}
	return t
}

func question(id, status string) Task {
	return Task{ID: id, Kind: "q", Title: "Q", Status: status, Prio: "P2", Tags: []string{}, Deps: []string{}}
}

var someTasks = []Task{
	task("T-0001", "todo", "P2", "autopilot"),
	task("T-0002", "inbox", "P1", "autopilot"),
	task("T-0003", "todo", "P0", "autopilot", "T-0002"),
	task("T-0004", "todo", "P3", "autopilot top"),
	task("T-0005", "todo", "P0", "other"),
	task("T-0006", "todo", "P1", "autopilot"),
}

// ranked marks the window ending in 200 min as already ranked.
func ranked(more ...string) map[string]string {
	m := map[string]string{"rank.for": "@12000", "curator.last": ""}
	for i := 0; i+1 < len(more); i += 2 {
		m[more[i]] = more[i+1]
	}
	return m
}

func at(tier string, agents int, u5, u7 float64) plan.Result {
	return plan.Result{Tier: tier, Agents: agents, U5: u5, U7: u7, M5: 200, H7: 50, Src: "live-oauth"}
}

var scenarios = []scenario{
	{name: "normal", plan: at("MAX", 8, 0.1, 0.5), tasks: someTasks, state: ranked(),
		want: []string{"--unit=ap-t-0004", "--unit=ap-t-0002", "-m opus", "-e high", "mode=AUTO→HIGH"}, not: []string{"ap-t-0001", "ap-curator"}},
	{name: "normal tier, cap 4", plan: at("NORMAL", 8, 0.1, 0.5), tasks: someTasks, state: ranked("max", "4"),
		want: []string{"-m sonnet", "-e medium", "ap-t-0006", "ap-t-0001"}, not: []string{"ap-t-0003", "ap-t-0005"}},
	{name: "slow tier", plan: at("SLOW", 1, 0.1, 0.5), tasks: someTasks, state: ranked(), want: []string{"-m haiku", "-e low"}},
	{name: "mode MAX, normal tier", plan: at("NORMAL", 3, 0.1, 0.5), tasks: someTasks, state: ranked("mode", "MAX"), want: []string{"-m opus", "-e medium"}},
	{name: "not live", plan: at("NORMAL", 5, 0.1, 0.5), src: "snapshots FALLBACK", tasks: someTasks, state: ranked(),
		want: []string{"slots=1", "ap-t-0004"}, not: []string{"ap-t-0002"}},
	{name: "resume first", plan: at("HIGH", 1, 0.1, 0.5), tasks: append(someTasks[:len(someTasks):len(someTasks)], task("T-0009", "doing", "P3", "autopilot")),
		state: ranked(), want: []string{"ap-t-0009"}, not: []string{"ap-t-0004"}},
	{name: "scores", plan: at("HIGH", 1, 0.1, 0.5), tasks: []Task{task("T-0001", "todo", "P0", "autopilot"), task("T-0002", "todo", "P3", "autopilot")},
		state: ranked("scores.tsv", "T-0002\t1\t1\t5\t5\t1\told\nT-0002\t5\t5\t1\t1\t2\tnew"), want: []string{"ap-t-0002"}, not: []string{"ap-t-0001"}},
	{name: "escalated", plan: at("SLOW", 1, 0.1, 0.5), tasks: someTasks[:1], state: ranked("runs/T-0001.effort", "xhigh"), want: []string{"-m opus", "-e xhigh"}},
	{name: "attempts used up", plan: at("HIGH", 1, 0.1, 0.5), tasks: someTasks[:2], state: ranked("runs/T-0002", "4"),
		want: []string{"set T-0002 status=blocked", "ap-t-0001"}},
	{name: "parked on a running job", plan: at("HIGH", 1, 0.1, 0.5), tasks: someTasks[:2], jobs: []string{"job.service"},
		state: ranked("runs/T-0002.wait", "job.service"), want: []string{"ap-t-0001", "runs/T-0002.wait"}, not: []string{"--unit=ap-t-0002"}},
	{name: "job finished", plan: at("HIGH", 1, 0.1, 0.5), tasks: someTasks[:2], state: ranked("runs/T-0002.wait", "job.service"),
		want: []string{"--unit=ap-t-0002", "job job.service of T-0002 finished"}},
	{name: "already running", plan: at("HIGH", 8, 0.1, 0.5), tasks: someTasks[:2], running: []string{"T-0002"}, state: ranked(),
		want: []string{"slots=1", "--unit=ap-t-0001"}, not: []string{"--unit=ap-t-0002"}},
	{name: "full", plan: at("HIGH", 2, 0.1, 0.5), tasks: someTasks, running: []string{"T-0002", "T-0001"}, state: ranked(), want: []string{"slots=0"}, not: []string{"systemd-run"}},
	{name: "empty queue", plan: at("HIGH", 2, 0.1, 0.5), tasks: someTasks[4:5], state: ranked(), old: []string{"curator.last"},
		want: []string{"--unit=ap-curator", "-m opus", "-e medium"}},
	{name: "empty queue, eco", plan: at("HIGH", 2, 0.1, 0.5), state: ranked("mode", "ECO"), old: []string{"curator.last"}, want: []string{"--unit=ap-curator", "-m sonnet", "-e low"}},
	{name: "curator ran just now", plan: at("HIGH", 2, 0.1, 0.5), state: ranked(), not: []string{"ap-curator"}},
	{name: "unblock answered", plan: at("HIGH", 1, 0.1, 0.5), state: ranked(),
		tasks: []Task{task("T-0001", "blocked", "P1", "autopilot", "T-0007", "Q-0001", "Q-0002"), task("T-0002", "blocked", "P1", "autopilot", "Q-0003"),
			question("Q-0001", "answered"), question("Q-0002", "answered"), question("Q-0003", "open")},
		want: []string{"set T-0001 status=todo deps=T-0007 "}, not: []string{"set T-0002"}},
	{name: "stopped", plan: at("HIGH", 2, 0.1, 0.5), tasks: someTasks, state: ranked("stopped", ""), not: []string{"systemd-run"}},
	{name: "until reached", plan: at("HIGH", 2, 0.1, 0.5), tasks: someTasks, state: ranked("until", "@-5"), want: []string{"disable --now", "dc-notify -s ok -t autopilot off"}, not: []string{"systemd-run"}},
	{name: "until ahead", plan: at("HIGH", 1, 0.1, 0.5), tasks: someTasks, state: ranked("until", "@500"), want: []string{"systemd-run"}},
	{name: "no plan", noPlan: true, tasks: someTasks, state: ranked(), want: []string{"plan failed"}, not: []string{"systemd-run"}},
	{name: "drain", plan: at("HIGH", 0, 0.9, 0.5), tasks: someTasks, running: []string{"T-0001"}, state: ranked(), want: []string{"phase=drain"}, not: []string{"systemd-run"}},
	{name: "trickle", plan: at("HIGH", 0, 0.9, 0.5), tasks: someTasks, state: ranked(), want: []string{"--unit=ap-trickle", "-m sonnet", "-e medium", "T-0002 · P1 · Title of T-0002"}, not: []string{"T-0003 ·"}},
	{name: "trickle eco", plan: at("HIGH", 0, 0.96, 0.5), tasks: someTasks, state: ranked(), want: []string{"--unit=ap-trickle", "-m haiku", "-e low", "TINY"}},
	{name: "trickle over hold", plan: at("PAUSE", 0, 0.98, 0.5), tasks: someTasks, state: ranked("hold", ""), want: []string{"hold lifted", "--unit=ap-trickle"}},
	{name: "trickle running", plan: at("PAUSE", 0, 0.98, 0.5), tasks: someTasks, running: []string{"trickle"}, state: ranked(), want: []string{"phase=trickle"}, not: []string{"systemd-run"}},
	{name: "trickle hold", plan: at("PAUSE", 0, 0.996, 0.5), tasks: someTasks, running: []string{"trickle"}, state: ranked(), want: []string{"HOLD"}, not: []string{"systemd-run", "KILL"}},
	{name: "trickle off", plan: at("HIGH", 0, 0.9, 0.5), tasks: someTasks, state: ranked("trickle-off", ""), want: []string{"phase=drain"}, not: []string{"systemd-run"}},
	{name: "trickle, all parked", plan: at("HIGH", 0, 0.9, 0.5), tasks: someTasks[:1], jobs: []string{"j.service"}, state: ranked("runs/T-0001.wait", "j.service"), want: []string{"queue empty"}, not: []string{"systemd-run"}},
	{name: "hold", plan: at("PAUSE", 0, 0.975, 0.5), tasks: someTasks, running: []string{"T-0001"}, state: ranked(), want: []string{"HOLD u5=0.975", "file hold"}},
	{name: "hold 7d", plan: at("LEAN", 0, 0.2, 0.986), tasks: someTasks, state: ranked(), want: []string{"HOLD"}, not: []string{"systemd-run"}},
	{name: "kill", plan: at("PAUSE", 0, 0.99, 0.5), tasks: someTasks, running: []string{"T-0001", "T-0002"}, state: ranked(), want: []string{"KILL", "stop --no-block ap-t-0001.service ap-t-0002.service"}},
	{name: "kill 7d, none running", plan: at("LEAN", 0, 0.2, 0.995), tasks: someTasks, state: ranked(), want: []string{"file hold"}, not: []string{"KILL", "systemd-run"}},
	{name: "hold, same window", plan: at("HIGH", 2, 0.6, 0.5), tasks: someTasks, state: ranked("hold", ""), want: []string{"file hold"}, not: []string{"systemd-run"}},
	{name: "resume", plan: at("HIGH", 2, 0.02, 0.5), tasks: someTasks, state: ranked("hold", "", "trickle-off", ""), want: []string{"RESUME", "-t autopilot resumed", "systemd-run"}, not: []string{"file hold", "file trickle-off"}},
	{name: "ranker, new window", plan: at("MAX", 8, 0.02, 0.5), tasks: someTasks, state: map[string]string{"rank.for": "@-9000"}, want: []string{"--unit=ap-ranker", "-m sonnet", "-e medium", "ranker first"}, not: []string{"ap-t-"}},
	{name: "ranker, first run", plan: at("MAX", 8, 0.02, 0.5), tasks: someTasks, want: []string{"--unit=ap-ranker"}},
	{name: "ranker, window not open", plan: plan.Result{Tier: "MAX", Agents: 8, U7: 0.5, M5: 300, Src: "live-oauth"}, tasks: someTasks, want: []string{"reset not started", "--unit=ap-ranker", "pending"}},
	{name: "ranker, adopts window", plan: at("MAX", 1, 0.02, 0.5), tasks: someTasks, state: map[string]string{"rank.for": "pending"}, want: []string{"--unit=ap-t-0004"}, not: []string{"file rank.for pending"}},
	{name: "ranker pending, recent", plan: plan.Result{Tier: "MAX", Agents: 1, U7: 0.5, M5: 300, Src: "live-oauth"}, tasks: someTasks,
		state: map[string]string{"rank.for": "pending", "runs/ranker.start": "@-300"}, want: []string{"--unit=ap-t-0004"}},
	{name: "ranker pending, long ago", plan: plan.Result{Tier: "MAX", Agents: 1, U7: 0.5, M5: 300, Src: "live-oauth"}, tasks: someTasks,
		state: map[string]string{"rank.for": "pending", "runs/ranker.start": "@-3000"}, want: []string{"--unit=ap-ranker"}},
	{name: "ranker running", plan: at("MAX", 8, 0.02, 0.5), tasks: someTasks, running: []string{"ranker"}, state: ranked("runs/ranker.start", "@-600"), want: []string{"workers wait"}, not: []string{"systemd-run"}},
	{name: "ranker too slow", plan: at("MAX", 8, 0.02, 0.5), tasks: someTasks, running: []string{"ranker"}, state: ranked("runs/ranker.start", "@-2000"), want: []string{"--unit=ap-t-0004"}},
	{name: "new window, mostly used", plan: at("HIGH", 0, 0.9, 0.5), tasks: someTasks, running: []string{"T-0001"}, state: map[string]string{"rank.for": "@-9000"}, not: []string{"ap-ranker"}},
	{name: "ended ok", ended: []string{"T-0001", "success"}, state: ranked("runs/T-0001.start", "@-60", "fastfail", "1"), want: []string{"start --no-block", "file fastfail 0", "file runs/T-0001 1"}},
	{name: "ended long failure", ended: []string{"T-0001", "timeout"}, state: ranked("runs/T-0001.start", "@-900", "runs/T-0001", "2"), want: []string{"file runs/T-0001 3"}},
	{name: "ended fast failure", ended: []string{"T-0001", "exit-code"}, state: ranked("runs/T-0001.start", "@-60"), want: []string{"fast failure 1", "start --no-block"}},
	{name: "ended second fast failure", ended: []string{"T-0001", "exit-code"}, state: ranked("runs/T-0001.start", "@-60", "fastfail", "1"), want: []string{"file stopped", "-t autopilot stopped"}, not: []string{"start --no-block"}},
	{name: "ended in hold", ended: []string{"T-0001", "exit-code"}, state: ranked("hold", "", "runs/T-0001.start", "@-60"), want: []string{"not counted"}, not: []string{"start --no-block"}},
}

// sandbox builds HOME with the stand-ins and the state dir.
func (sc scenario) sandbox(t *testing.T, stateRel string) (dir, st string) {
	t.Helper()
	dir = t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, s string) {
		t.Helper()
		must(os.MkdirAll(filepath.Dir(p), 0o755))
		must(os.WriteFile(p, []byte(s), 0o644))
	}
	for _, n := range []string{"sz", "claude-budget", "systemctl", "systemd-run", "dc-notify", "centrala", "szmelc-autopilot", "agentic"} {
		p := filepath.Join(dir, ".local/bin", n)
		write(p, shim)
		must(os.Chmod(p, 0o755))
	}
	st = filepath.Join(dir, stateRel)
	must(os.MkdirAll(filepath.Join(st, "runs"), 0o755))
	now := time.Now()
	for f, c := range sc.state {
		var off int64
		if _, err := fmt.Sscanf(c, "@%d", &off); err == nil {
			c = fmt.Sprint(now.Unix() + off)
		}
		if c != "" {
			c += "\n"
		}
		write(filepath.Join(st, f), c)
	}
	for _, f := range sc.old {
		must(os.Chtimes(filepath.Join(st, f), now.Add(-24*time.Hour), now.Add(-24*time.Hour)))
	}
	p := sc.plan
	if sc.src != "" {
		p.Src = sc.src
	}
	b, _ := json.Marshal(p)
	write(filepath.Join(dir, "plan.json"), string(b))
	if sc.noPlan {
		write(filepath.Join(dir, "plan-fails"), "")
	}
	tasks := sc.tasks
	if tasks == nil {
		tasks = []Task{}
	}
	b, _ = json.Marshal(tasks)
	write(filepath.Join(dir, "tasks.json"), string(b))
	var units []string
	for _, id := range sc.running {
		units = append(units, unitOf(id)+".service")
	}
	lines := func(s []string) string {
		if len(s) == 0 {
			return ""
		}
		return strings.Join(s, "\n") + "\n"
	}
	write(filepath.Join(dir, "running"), lines(units))
	write(filepath.Join(dir, "jobs"), lines(sc.jobs))
	return dir, st
}

var (
	stampRe = regexp.MustCompile(`\d{4}-\d\d-\d\d \d\d:\d\d:\d\d`)
	epochRe = regexp.MustCompile(`\b1[789]\d{8}\b`)
	clockRe = regexp.MustCompile(`\(reset \d\d:\d\d\)`)
	secsRe  = regexp.MustCompile(`after \d+s`)
	zeroRe  = regexp.MustCompile(`(BP_\w+=0\.\d*?)0+\b`) // 0.10 = 0.1
)

// transcript is every recorded command plus the state dir, times normalized.
func transcript(t *testing.T, dir, st string) string {
	t.Helper()
	var b strings.Builder
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	for _, c := range strings.Split(string(calls), "\x1e") {
		if c != "" {
			b.WriteString("call " + strings.ReplaceAll(c, "\x1f", " ") + "\n")
		}
	}
	var files []string
	_ = filepath.Walk(st, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && fi.Name() != "lock" {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	for _, p := range files {
		c, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(st, p)
		b.WriteString(strings.TrimRight("file "+rel+" "+string(c), " \n") + "\n")
	}
	env, _ := os.ReadFile(filepath.Join(dir, "bp-env"))
	b.WriteString("env " + strings.ReplaceAll(string(env), "\n", " ") + "\n")
	out := strings.ReplaceAll(b.String(), dir, "$HOME")
	for re, to := range map[*regexp.Regexp]string{stampRe: "TIME", epochRe: "EPOCH", clockRe: "(reset HH:MM)", secsRe: "after Ns"} {
		out = re.ReplaceAllString(out, to)
	}
	return zeroRe.ReplaceAllString(out, "$1")
}

// clean removes everything the caller's shell could leak into a run.
func clean(t *testing.T, dir string) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "AP_") || strings.HasPrefix(k, "BP_") || strings.HasPrefix(k, "SZ_") || strings.HasPrefix(k, "XDG_") {
			t.Setenv(k, "")
			os.Unsetenv(k)
		}
	}
	t.Setenv("PATH", os.Getenv("PATH")) // UsePath replaces it; restore afterwards
	t.Setenv("HOME", dir)
	t.Setenv("SANDBOX", dir)
}

func (sc scenario) runGo(t *testing.T, dir string, cfg Config) {
	t.Helper()
	e := New(cfg)
	e.UsePath()
	var err error
	if sc.ended != nil {
		err = e.Ended(context.Background(), sc.ended[0], sc.ended[1])
	} else {
		err = e.Tick(context.Background())
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestScenarios(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("needs bash for the stand-in programs")
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			dir, st := sc.sandbox(t, ".local/state/agentic/autopilot")
			clean(t, dir)
			sc.runGo(t, dir, parityConfig())
			got := transcript(t, dir, st)
			for _, w := range sc.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in:\n%s", w, got)
				}
			}
			for _, w := range sc.not {
				if strings.Contains(got, w) {
					t.Errorf("unexpected %q in:\n%s", w, got)
				}
			}
		})
	}
}

func TestLegacyParity(t *testing.T) {
	legacy, cfgPath := os.Getenv("AUTOPILOT_LEGACY"), os.Getenv("AUTOPILOT_LEGACY_CONFIG")
	if legacy == "" || cfgPath == "" {
		t.Skip("set AUTOPILOT_LEGACY and AUTOPILOT_LEGACY_CONFIG to compare with the bash prototype")
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Self = "szmelc-autopilot"
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			const rel = ".local/state/szmelc-autopilot"
			dir, st := sc.sandbox(t, rel)
			clean(t, dir)
			args := []string{legacy, "tick"}
			if sc.ended != nil {
				args = []string{legacy, "ended", sc.ended[0]}
				t.Setenv("SERVICE_RESULT", sc.ended[1])
			}
			c := exec.Command("bash", args...)
			c.Env = append(os.Environ(), "PATH=/usr/bin:/bin")
			if out, err := c.CombinedOutput(); err != nil {
				t.Fatalf("prototype: %v\n%s", err, out)
			}
			want := transcript(t, dir, st)

			dir, st = sc.sandbox(t, rel)
			clean(t, dir)
			c2 := cfg
			c2.StateDir, c2.Path = st, dir+"/.local/bin:/usr/local/bin:/usr/bin:/bin"
			sc.runGo(t, dir, c2)
			if got := transcript(t, dir, st); got != want {
				t.Errorf("--- prototype\n%s\n--- go\n%s", want, got)
			}
		})
	}
}

// parityConfig is DefaultConfig without the Go-only regulator and daily review.
func parityConfig() Config {
	c := DefaultConfig()
	c.Limits.RegulateEveryS, c.Limits.ReviewEveryS = 0, 0
	return c
}
