package zcode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// DefaultBin is the command that runs the ZCode CLI (a wrapper on PATH that
// finds the bundled zcode.cjs and its node runtime). Override with
// $ZCODE_BIN or a flag.
const DefaultBin = "zcode"

// Bin resolves the zcode command: flag value, else $ZCODE_BIN, else DefaultBin.
func Bin(flag string) string {
	if flag != "" {
		return flag
	}
	if v := os.Getenv("ZCODE_BIN"); v != "" {
		return v
	}
	return DefaultBin
}

// Proc is a running `zcode app-server` with a Conn on its stdio.
type Proc struct {
	Conn  *Conn
	cmd   *exec.Cmd
	stdin io.WriteCloser
	tail  *tailBuf
	wait  chan error
}

// Start launches `<bin> app-server` in dir. setup runs before the reader
// starts (it installs the Conn's handlers, e.g. NewSession).
func Start(bin, dir string, setup func(*Conn)) (*Proc, error) {
	cmd := exec.Command(bin, "app-server")
	cmd.Dir = dir
	ownGroup(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	tail := &tailBuf{max: 4096}
	cmd.Stderr = tail // drained by os/exec, so the child never blocks on it
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("%s not found (install the zcode wrapper or set $ZCODE_BIN / --zcode-bin)", bin)
		}
		return nil, err
	}
	p := &Proc{Conn: NewConn(stdout, stdin), cmd: cmd, stdin: stdin, tail: tail, wait: make(chan error, 1)}
	if setup != nil {
		setup(p.Conn)
	}
	go p.Conn.Serve()
	go func() { <-p.Conn.Done(); p.wait <- cmd.Wait() }()
	return p, nil
}

// Stderr is the last few KB the app-server wrote to stderr.
func (p *Proc) Stderr() string { return strings.TrimSpace(p.tail.String()) }

// Close ends the server: stdin EOF, then kill its process group after grace.
func (p *Proc) Close(grace time.Duration) error {
	_ = p.stdin.Close()
	select {
	case err := <-p.wait:
		return err
	case <-time.After(grace):
	}
	killGroup(p.cmd)
	select {
	case err := <-p.wait:
		return err
	case <-time.After(5 * time.Second): // a grandchild outside the group still holds stdout
		return errors.New("app-server did not exit after kill")
	}
}

// With starts a server, runs f with its Conn and closes it.
func With(ctx context.Context, bin, dir string, setup func(*Conn), f func(*Conn) error) error {
	p, err := Start(bin, dir, setup)
	if err != nil {
		return err
	}
	ferr := f(p.Conn)
	_ = p.Close(5 * time.Second)
	if ferr != nil && p.Stderr() != "" && ctx.Err() == nil {
		return fmt.Errorf("%w\napp-server stderr: %s", ferr, lastLine(p.Stderr()))
	}
	return ferr
}

func lastLine(s string) string {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// tailBuf keeps the last max bytes written.
type tailBuf struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tailBuf) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if over := len(t.b) - t.max; over > 0 {
		t.b = append(t.b[:0], t.b[over:]...)
	}
	return len(p), nil
}

func (t *tailBuf) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}
