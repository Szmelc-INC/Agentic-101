package backup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
	"github.com/Szmelc-INC/Agentic-101/internal/snapshot"
)

// Unit names of the scheduled backup.
const (
	ServiceName = "agentic-backup.service"
	TimerName   = "agentic-backup.timer"
	// EnvFile is read by the service if present (mode 0600): put
	// AGENTIC_BACKUP_PASSPHRASE / _RECIPIENT there for encrypted runs.
	EnvFile = "%h/.config/agentic/backup.env"
)

// Runner runs an external command (tests inject a fake).
type Runner func(name string, args ...string) ([]byte, error)

// ExecRunner runs commands for real.
func ExecRunner(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

// Schedule describes the scheduled run.
type Schedule struct {
	Every     string   `json:"every"`  // daily | weekly | hourly | monthly | systemd OnCalendar
	Scopes    []string `json:"scopes"` // validated scope specs
	PruneKeep int      `json:"prune_keep"`
	Encrypt   bool     `json:"encrypt"`
	Exe       string   `json:"exe"` // absolute path of the agentic binary
}

// ScheduleResult reports install/remove.
type ScheduleResult struct {
	Mode       string     `json:"mode"` // systemd | cron
	Service    string     `json:"service,omitempty"`
	Timer      string     `json:"timer,omitempty"`
	OnCalendar string     `json:"on_calendar,omitempty"`
	CronLine   string     `json:"cron_line,omitempty"`
	Ran        [][]string `json:"ran,omitempty"` // systemctl commands run
	Note       string     `json:"note,omitempty"`
}

// ScheduleStatus reports what is installed.
type ScheduleStatus struct {
	Installed  bool   `json:"installed"`
	Service    string `json:"service"`
	Timer      string `json:"timer"`
	OnCalendar string `json:"on_calendar,omitempty"`
	ExecStart  string `json:"exec_start,omitempty"`
	Systemctl  bool   `json:"systemctl"`
	Enabled    string `json:"enabled,omitempty"`
	Active     string `json:"active,omitempty"`
	Next       string `json:"next,omitempty"`
}

// UnitDir is $XDG_CONFIG_HOME/systemd/user (default ~/.config/systemd/user).
func UnitDir() (string, error) {
	if d := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "systemd", "user"), nil
	}
	home, err := harness.Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "systemd", "user"), nil
}

func hasControl(s string) bool { return strings.ContainsFunc(s, unicode.IsControl) }

// OnCalendar maps --every to a systemd OnCalendar expression.
func OnCalendar(every string) (string, error) {
	switch every {
	case "":
		return "daily", nil
	case "hourly", "daily", "weekly", "monthly":
		return every, nil
	}
	if hasControl(every) || len(every) > 128 || strings.ContainsAny(every, "%\\\"'") {
		return "", fmt.Errorf("invalid --every %q", every)
	}
	return every, nil
}

var cronSpecs = map[string]string{"hourly": "17 * * * *", "daily": "17 3 * * *", "weekly": "17 3 * * 1", "monthly": "17 3 1 * *"}

// Args is the backup command line the schedule runs (without the binary).
func (s Schedule) Args() []string {
	args := []string{"backup", "run", "--no-color"}
	for _, sc := range s.Scopes {
		args = append(args, "--scope", sc)
	}
	if s.Encrypt {
		args = append(args, "--encrypt")
	}
	if s.PruneKeep > 0 {
		args = append(args, "--prune-keep", strconv.Itoa(s.PruneKeep))
	}
	return args
}

func (s Schedule) validate() error {
	if !filepath.IsAbs(s.Exe) || hasControl(s.Exe) {
		return fmt.Errorf("binary path %q must be absolute", s.Exe)
	}
	if _, err := ParseScopes(s.Scopes); err != nil {
		return err
	}
	if s.PruneKeep < 0 {
		return errors.New("--prune-keep must not be negative")
	}
	_, err := OnCalendar(s.Every)
	return err
}

// systemdQuote quotes one ExecStart word: specifiers (%) and variables ($)
// are escaped, words with spaces or quotes are double-quoted.
func systemdQuote(w string) string {
	w = strings.ReplaceAll(w, "%", "%%")
	w = strings.ReplaceAll(w, "$", "$$")
	if w != "" && !strings.ContainsAny(w, " \t\"'\\;") {
		return w
	}
	w = strings.ReplaceAll(w, `\`, `\\`)
	w = strings.ReplaceAll(w, `"`, `\"`)
	return `"` + w + `"`
}

// shellQuote single-quotes a word for sh (and escapes % for crontab).
func shellQuote(w string) string {
	if w != "" && strings.Trim(w, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._:=+-,@") == "" {
		return w
	}
	return "'" + strings.ReplaceAll(strings.ReplaceAll(w, "'", `'\''`), "%", `\%`) + "'"
}

// ServiceUnit renders agentic-backup.service.
func ServiceUnit(s Schedule) string {
	words := []string{systemdQuote(s.Exe)}
	for _, a := range s.Args() {
		words = append(words, systemdQuote(a))
	}
	return "# Written by `agentic backup schedule install`; remove with `agentic backup schedule remove`.\n" +
		"[Unit]\n" +
		"Description=agentic: scheduled backup\n" +
		"Documentation=https://github.com/Szmelc-INC/Agentic-101/blob/main/docs/agentic-backup.md\n\n" +
		"[Service]\n" +
		"Type=oneshot\n" +
		"# Optional secrets for --encrypt (mode 0600), never written into this unit.\n" +
		"EnvironmentFile=-" + EnvFile + "\n" +
		"ExecStart=" + strings.Join(words, " ") + "\n" +
		"Nice=10\n" +
		"IOSchedulingClass=idle\n"
}

// TimerUnit renders agentic-backup.timer.
func TimerUnit(onCalendar string) string {
	return "# Written by `agentic backup schedule install`.\n" +
		"[Unit]\n" +
		"Description=agentic: scheduled backup timer\n\n" +
		"[Timer]\n" +
		"OnCalendar=" + onCalendar + "\n" +
		"Persistent=true\n" +
		"RandomizedDelaySec=10min\n\n" +
		"[Install]\n" +
		"WantedBy=timers.target\n"
}

// CronLine is the crontab equivalent (named --every values only).
func CronLine(s Schedule) (string, error) {
	spec, ok := cronSpecs[orDefault(s.Every, "daily")]
	if !ok {
		return "", fmt.Errorf("no cron equivalent for --every %q (use hourly, daily, weekly or monthly)", s.Every)
	}
	words := []string{shellQuote(s.Exe)}
	for _, a := range s.Args() {
		words = append(words, shellQuote(a))
	}
	return spec + " " + strings.Join(words, " "), nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func unitPaths() (string, string, error) {
	d, err := UnitDir()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(d, ServiceName), filepath.Join(d, TimerName), nil
}

// Install writes the user units and enables the timer. Without systemctl it
// writes nothing and returns the crontab line to add instead.
func Install(s Schedule, run Runner) (ScheduleResult, error) {
	if err := s.validate(); err != nil {
		return ScheduleResult{}, err
	}
	cal, _ := OnCalendar(s.Every)
	sysctl, err := LookPath("systemctl")
	if err != nil {
		line, cerr := CronLine(s)
		if cerr != nil {
			return ScheduleResult{}, fmt.Errorf("systemctl not found and %w", cerr)
		}
		return ScheduleResult{Mode: "cron", CronLine: line,
			Note: "systemctl not found: add this line with `crontab -e`"}, nil
	}
	svc, tmr, err := unitPaths()
	if err != nil {
		return ScheduleResult{}, err
	}
	if err := os.MkdirAll(filepath.Dir(svc), 0o755); err != nil {
		return ScheduleResult{}, err
	}
	if err := snapshot.WriteFileAtomic(svc, []byte(ServiceUnit(s)), 0o644); err != nil {
		return ScheduleResult{}, err
	}
	if err := snapshot.WriteFileAtomic(tmr, []byte(TimerUnit(cal)), 0o644); err != nil {
		return ScheduleResult{}, err
	}
	r := ScheduleResult{Mode: "systemd", Service: svc, Timer: tmr, OnCalendar: cal}
	for _, args := range [][]string{{"--user", "daemon-reload"}, {"--user", "enable", "--now", TimerName}} {
		r.Ran = append(r.Ran, append([]string{"systemctl"}, args...))
		if out, err := run(sysctl, args...); err != nil {
			return r, fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
	}
	return r, nil
}

// Remove disables the timer and deletes the units.
func Remove(run Runner) (ScheduleResult, error) {
	svc, tmr, err := unitPaths()
	if err != nil {
		return ScheduleResult{}, err
	}
	r := ScheduleResult{Mode: "systemd", Service: svc, Timer: tmr}
	sysctl, lerr := LookPath("systemctl")
	if lerr == nil {
		args := []string{"--user", "disable", "--now", TimerName}
		r.Ran = append(r.Ran, append([]string{"systemctl"}, args...))
		run(sysctl, args...) // not loaded / not enabled is fine
	}
	for _, p := range []string{tmr, svc} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return r, err
		}
	}
	if lerr == nil {
		r.Ran = append(r.Ran, []string{"systemctl", "--user", "daemon-reload"})
		if out, err := run(sysctl, "--user", "daemon-reload"); err != nil {
			return r, fmt.Errorf("systemctl --user daemon-reload: %v: %s", err, strings.TrimSpace(string(out)))
		}
	} else {
		r.Mode, r.Note = "cron", "systemctl not found: remove the agentic backup line with `crontab -e`"
	}
	return r, nil
}

// Status reads the installed units and asks systemctl about the timer.
func Status(run Runner) (ScheduleStatus, error) {
	svc, tmr, err := unitPaths()
	if err != nil {
		return ScheduleStatus{}, err
	}
	st := ScheduleStatus{Service: svc, Timer: tmr}
	if b, err := os.ReadFile(svc); err == nil {
		st.Installed = true
		st.ExecStart = unitValue(string(b), "ExecStart")
	}
	if b, err := os.ReadFile(tmr); err == nil {
		st.OnCalendar = unitValue(string(b), "OnCalendar")
	} else {
		st.Installed = false
	}
	sysctl, err := LookPath("systemctl")
	if err != nil {
		return st, nil
	}
	st.Systemctl = true
	if out, _ := run(sysctl, "--user", "is-enabled", TimerName); len(out) > 0 {
		st.Enabled = firstLine(string(out))
	}
	if out, _ := run(sysctl, "--user", "is-active", TimerName); len(out) > 0 {
		st.Active = firstLine(string(out))
	}
	if out, err := run(sysctl, "--user", "show", TimerName, "--property=NextElapseUSecRealtime", "--value"); err == nil {
		st.Next = firstLine(string(out))
	}
	return st, nil
}

func unitValue(unit, key string) string {
	for _, l := range strings.Split(unit, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), key+"="); ok {
			return v
		}
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}
