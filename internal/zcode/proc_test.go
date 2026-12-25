package zcode

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeEnv = "ZCODE_RUN_FAKE_APP_SERVER"

// TestMain lets the test binary act as `zcode app-server` (helper process).
func TestMain(m *testing.M) {
	if os.Getenv(fakeEnv) == "1" {
		f := &fake{t: &stderrTB{}, in: bufio.NewReader(os.Stdin), out: os.Stdout, answers: map[string]frame{},
			finish: "completed", result: "success", waitResp: make(chan frame, 16)}
		f.serve() // returns on stdin EOF
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// stderrTB reports helper-process errors on stderr (Proc keeps its tail).
type stderrTB struct{ testing.TB }

func (stderrTB) Errorf(format string, args ...any) {
	os.Stderr.WriteString("fake: " + strings.TrimSpace(fmt.Sprintf(format, args...)) + "\n")
}
func (stderrTB) Helper() {}

func TestProcessEndToEnd(t *testing.T) {
	t.Setenv(fakeEnv, "1")
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	var ss *Session
	var r *Result
	o := opts()
	o.Workspace = t.TempDir()
	err = With(context.Background(), exe, o.Workspace, func(c *Conn) { ss = NewSession(c, o) }, func(*Conn) error {
		var rerr error
		r, rerr = ss.Run(context.Background())
		return rerr
	})
	if err != nil || !r.OK || r.Response != "hello" || r.Usage == nil || r.Usage.TotalTokens != 120 {
		t.Fatalf("err %v result %+v", err, r)
	}
}

func TestProcessMissingBinary(t *testing.T) {
	err := With(context.Background(), "zcode-run-no-such-binary", t.TempDir(), nil, func(*Conn) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("err %v", err)
	}
}

func TestCloseKillsStuckServer(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "stuck")
	// ignores stdin EOF, so only the kill after grace ends it
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := Start(bin, dir, nil)
	if err != nil {
		t.Skip(err)
	}
	start := time.Now()
	_ = p.Close(200 * time.Millisecond)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Close took %s", d)
	}
}
