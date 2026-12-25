package backup

import (
	"errors"
	"os"
	"strings"
	"testing"
)

type fakeRunner struct{ calls []string }

func (f *fakeRunner) run(name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	switch {
	case len(args) > 1 && args[1] == "is-enabled":
		return []byte("enabled\n"), nil
	case len(args) > 1 && args[1] == "is-active":
		return []byte("active\n"), nil
	}
	return nil, nil
}

func withSystemctl(t *testing.T, present bool) {
	old := LookPath
	LookPath = func(f string) (string, error) {
		if f == "systemctl" && present {
			return "/usr/bin/systemctl", nil
		}
		return "", errors.New("not found")
	}
	t.Cleanup(func() { LookPath = old })
}

func TestScheduleSystemd(t *testing.T) {
	e := setup(t)
	withSystemctl(t, true)
	fr := &fakeRunner{}
	s := Schedule{Every: "weekly", Scopes: []string{"harness:claude-code", "sessions:" + e.root}, PruneKeep: 14,
		Exe: "/opt/agentic bin/agentic"}
	r, err := Install(s, fr.run)
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := UnitDir()
	if !strings.HasPrefix(dir, os.Getenv("XDG_CONFIG_HOME")) || r.Service != dir+"/"+ServiceName {
		t.Fatalf("unit dir %s / %+v", dir, r)
	}
	svc, _ := os.ReadFile(r.Service)
	tmr, _ := os.ReadFile(r.Timer)
	wantExec := `ExecStart="/opt/agentic bin/agentic" backup run --no-color --scope harness:claude-code --scope "sessions:` +
		e.root + `" --prune-keep 14`
	if !strings.Contains(string(svc), wantExec+"\n") || !strings.Contains(string(svc), "EnvironmentFile=-%h/.config/agentic/backup.env") {
		t.Fatalf("service:\n%s\nwant %s", svc, wantExec)
	}
	if !strings.Contains(string(tmr), "OnCalendar=weekly\n") || !strings.Contains(string(tmr), "WantedBy=timers.target") {
		t.Fatalf("timer:\n%s", tmr)
	}
	want := []string{"/usr/bin/systemctl --user daemon-reload", "/usr/bin/systemctl --user enable --now agentic-backup.timer"}
	if strings.Join(fr.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls: %v", fr.calls)
	}
	st, err := Status(fr.run)
	if err != nil || !st.Installed || st.OnCalendar != "weekly" || st.Enabled != "enabled" || st.Active != "active" ||
		!strings.Contains(st.ExecStart, "--prune-keep 14") {
		t.Fatalf("status: %+v %v", st, err)
	}
	fr.calls = nil
	if _, err := Remove(fr.run); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(r.Service); err == nil {
		t.Fatal("service kept")
	}
	if len(fr.calls) != 2 || !strings.Contains(fr.calls[0], "disable --now agentic-backup.timer") {
		t.Fatalf("remove calls: %v", fr.calls)
	}
	if st, _ := Status(fr.run); st.Installed {
		t.Fatal("still installed")
	}
}

func TestScheduleCronAndValidation(t *testing.T) {
	setup(t)
	withSystemctl(t, false)
	fr := &fakeRunner{}
	r, err := Install(Schedule{Every: "daily", Scopes: []string{"harness"}, Exe: "/usr/bin/agentic", Encrypt: true}, fr.run)
	if err != nil {
		t.Fatal(err)
	}
	if r.Mode != "cron" || r.CronLine != "17 3 * * * /usr/bin/agentic backup run --no-color --scope harness --encrypt" || len(fr.calls) != 0 {
		t.Fatalf("cron: %+v %v", r, fr.calls)
	}
	dir, _ := UnitDir()
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("units written without systemctl")
	}
	if _, err := Install(Schedule{Every: "Mon *-*-* 04:00", Scopes: []string{"harness"}, Exe: "/usr/bin/agentic"}, fr.run); err == nil {
		t.Fatal("cron accepted a raw OnCalendar")
	}
	withSystemctl(t, true)
	for _, bad := range []Schedule{
		{Every: "daily\nExecStart=/bin/evil", Scopes: []string{"harness"}, Exe: "/usr/bin/agentic"},
		{Every: "daily", Scopes: []string{"harness\n[Service]"}, Exe: "/usr/bin/agentic"},
		{Every: "daily", Scopes: []string{"harness"}, Exe: "agentic"},
		{Every: "daily", Scopes: nil, Exe: "/usr/bin/agentic"},
	} {
		if _, err := Install(bad, fr.run); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if len(fr.calls) != 0 {
		t.Fatalf("ran systemctl for invalid input: %v", fr.calls)
	}
	if got := systemdQuote("50%$x"); got != "50%%$$x" {
		t.Fatalf("quote: %s", got)
	}
}
