package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Szmelc-INC/Agentic-101/internal/backup"
)

func backupEnv(t *testing.T) (home, root string) {
	t.Helper()
	tmp := t.TempDir()
	home, root = filepath.Join(tmp, "home"), board(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "config"))
	t.Setenv(backup.EnvPassphrase, "")
	t.Setenv(backup.EnvRecipient, "")
	os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{"a":1}`), 0o600)
	os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte("tok"), 0o600)
	return home, root
}

func TestBackupCLI(t *testing.T) {
	home, root := backupEnv(t)
	var res struct {
		Backup backup.Entry `json:"backup"`
	}
	if err := json.Unmarshal([]byte(run(t, "backup", "run", "--json", "--root", root, "-l", "cli")), &res); err != nil {
		t.Fatal(err)
	}
	b := res.Backup
	if len(b.Scopes) != 2 || b.Scopes[1] != "sessions:"+root || b.Files != 2 {
		t.Fatalf("default scopes: %+v", b)
	}
	var es []backup.Entry
	json.Unmarshal([]byte(run(t, "backup", "list", "--json")), &es)
	if len(es) != 1 || es[0].ID != b.ID {
		t.Fatalf("list: %+v", es)
	}
	if out := run(t, "backup", "list"); !strings.Contains(out, b.ID) || !strings.Contains(out, "SCOPES") {
		t.Fatalf("list table:\n%s", out)
	}
	var v backup.VerifyResult
	json.Unmarshal([]byte(run(t, "backup", "verify", "latest", "--json")), &v)
	if !v.OK || v.Files != 2 {
		t.Fatalf("verify: %+v", v)
	}
	out := filepath.Join(t.TempDir(), "r")
	run(t, "backup", "restore", b.ID, "--to", out)
	got, _ := os.ReadFile(filepath.Join(out, "harness", "claude-code", ".claude", "settings.json"))
	if string(got) != `{"a":1}` {
		t.Fatalf("restored: %q", got)
	}
	os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{"a":2}`), 0o600)
	txt := run(t, "backup", "restore", b.ID, "--scope", "harness")
	if !strings.Contains(txt, "undo:") || !strings.Contains(txt, "snapshot restore claude-code") {
		t.Fatalf("restore text:\n%s", txt)
	}
	run(t, "backup", "run", "--scope", "data")
	var pr struct{ Removed []string }
	json.Unmarshal([]byte(run(t, "backup", "prune", "--keep", "1", "--json")), &pr)
	if len(pr.Removed) != 1 || pr.Removed[0] != b.ID {
		t.Fatalf("prune: %+v", pr)
	}
}

func TestBackupScheduleCLI(t *testing.T) {
	_, root := backupEnv(t)
	var calls []string
	oldR, oldE, oldL := BackupRunner, BackupExe, backup.LookPath
	BackupRunner = func(name string, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, nil
	}
	BackupExe = func() (string, error) { return "/usr/bin/agentic", nil }
	backup.LookPath = func(f string) (string, error) {
		if f == "systemctl" {
			return "/usr/bin/systemctl", nil
		}
		return "", errors.New("no")
	}
	t.Cleanup(func() { BackupRunner, BackupExe, backup.LookPath = oldR, oldE, oldL })
	var r backup.ScheduleResult
	json.Unmarshal([]byte(run(t, "backup", "schedule", "install", "--every", "weekly", "--scope", "harness,sessions",
		"--root", root, "--json")), &r)
	svc, err := os.ReadFile(r.Service)
	if err != nil || !strings.Contains(string(svc), "/usr/bin/agentic backup run --no-color --scope harness:claude-code --scope sessions:"+root+" --prune-keep 14") {
		t.Fatalf("service %v:\n%s", err, svc)
	}
	if !strings.HasPrefix(r.Service, os.Getenv("XDG_CONFIG_HOME")) || len(calls) != 2 {
		t.Fatalf("result %+v calls %v", r, calls)
	}
	if out := run(t, "backup", "schedule", "status"); !strings.Contains(out, "weekly") {
		t.Fatalf("status:\n%s", out)
	}
	run(t, "backup", "schedule", "remove")
	if _, err := os.Stat(r.Service); err == nil {
		t.Fatal("unit kept")
	}
}
