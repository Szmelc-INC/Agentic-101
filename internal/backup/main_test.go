package backup

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain points HOME and every XDG dir at a temp dir before any test runs,
// so no test can read or write the real home, data dir or systemd units.
func TestMain(m *testing.M) {
	d, err := os.MkdirTemp("", "backup-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", filepath.Join(d, "home"))
	os.Setenv("XDG_DATA_HOME", filepath.Join(d, "data"))
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(d, "config"))
	os.Unsetenv(EnvPassphrase)
	os.Unsetenv(EnvRecipient)
	os.Unsetenv(EnvIdentity)
	code := m.Run()
	os.RemoveAll(d)
	os.Exit(code)
}
