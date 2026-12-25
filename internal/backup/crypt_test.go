package backup

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGPG puts a gpg stand-in first on PATH: "encrypts" by prepending a
// marker, "decrypts" by stripping it, logs argv, and records what it read on
// fd 3 (the passphrase channel).
func fakeGPG(t *testing.T) (log, seen string) {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	bin := t.TempDir()
	log, seen = filepath.Join(bin, "argv.log"), filepath.Join(bin, "fd3.seen")
	script := `#!/bin/sh
echo "$@" >> "$FAKE_GPG_LOG"
case " $* " in *" --passphrase-fd 3 "*) read -r p <&3; printf '%s' "$p" > "$FAKE_GPG_SEEN";; esac
case " $* " in
  *" --decrypt "*) tail -c +9 ;;
  *) printf 'FAKEGPG1'; cat ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gpg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_GPG_LOG", log)
	t.Setenv("FAKE_GPG_SEEN", seen)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := LookPath
	LookPath = func(f string) (string, error) {
		if f == ToolAge {
			return "", errors.New("not found") // the host may have age; force gpg
		}
		return exec.LookPath(f)
	}
	t.Cleanup(func() { LookPath = old })
	return log, seen
}

func TestEncryptFakeGPG(t *testing.T) {
	e := setup(t)
	log, seen := fakeGPG(t)
	const pass = "correct horse battery staple"
	t.Setenv(EnvPassphrase, pass)
	ent, err := Run(scopes(t, "harness"), RunOptions{Encrypt: true})
	if err != nil {
		t.Fatal(err)
	}
	if ent.Encrypted != ToolGPG || !strings.HasSuffix(ent.File, ".tar.gz.gpg") {
		t.Fatalf("entry: %+v", ent)
	}
	raw, _ := os.ReadFile(ent.Path)
	if !strings.HasPrefix(string(raw), "FAKEGPG1") {
		t.Fatal("archive did not go through gpg")
	}
	if b, _ := os.ReadFile(seen); string(b) != pass {
		t.Fatalf("passphrase not passed on fd 3: %q", b)
	}
	argv, _ := os.ReadFile(log)
	if strings.Contains(string(argv), "horse") || !strings.Contains(string(argv), "--symmetric --cipher-algo AES256") {
		t.Fatalf("argv: %s", argv)
	}
	v, err := Verify(ent.ID, VerifyOptions{})
	if err != nil || !v.OK || !v.TarChecked {
		t.Fatalf("verify: %+v %v", v, err)
	}
	out := t.TempDir()
	if _, err := Restore(ent.ID, RestoreOptions{To: out}); err != nil {
		t.Fatal(err)
	}
	sameFile(t, filepath.Join(e.home, ".claude", "settings.json"), filepath.Join(out, "harness", "claude-code", ".claude", "settings.json"))

	// Without a passphrase the TUI-style verify checks the checksum only.
	t.Setenv(EnvPassphrase, "")
	v, err = Verify(ent.ID, VerifyOptions{NoPrompt: true})
	if err != nil || !v.OK || v.TarChecked || v.Note == "" {
		t.Fatalf("no-prompt verify: %+v %v", v, err)
	}
}

func TestEncryptNoTool(t *testing.T) {
	setup(t)
	old := LookPath
	LookPath = func(string) (string, error) { return "", errors.New("not found") }
	t.Cleanup(func() { LookPath = old })
	_, err := Run(scopes(t, "harness"), RunOptions{Encrypt: true})
	if err == nil || !strings.Contains(err.Error(), "neither found") {
		t.Fatalf("err: %v", err)
	}
	if es, _ := List(); len(es) != 0 {
		t.Fatal("indexed a backup without encryption")
	}
}

func TestEncryptAgeOnlyPassphrase(t *testing.T) {
	setup(t)
	old := LookPath
	LookPath = func(f string) (string, error) {
		if f == ToolAge {
			return "/usr/bin/age", nil
		}
		return "", errors.New("not found")
	}
	t.Cleanup(func() { LookPath = old })
	t.Setenv(EnvPassphrase, "x")
	if _, err := encrypter(); err == nil || strings.Contains(err.Error(), "x\"") {
		t.Fatalf("age + passphrase env: %v", err)
	}
	t.Setenv(EnvPassphrase, "")
	t.Setenv(EnvRecipient, "age1example")
	c, err := encrypter()
	if err != nil || c.tool != ToolAge || strings.Join(c.args, " ") != "-e -r age1example" {
		t.Fatalf("age recipient: %+v %v", c, err)
	}
}
