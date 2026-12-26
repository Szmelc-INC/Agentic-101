package autopilot

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// State is the state directory: one small text file per fact.
//
//	lock          flock(2) held during a tick
//	stopped       exists = spawning paused by a human (or by 2 fast failures)
//	hold          exists = budget hold: workers may only checkpoint
//	trickle-off   exists = no trickle phase until the next 5h reset
//	mode, max     overrides of config mode / max_workers
//	until         epoch after which the timer disables itself
//	rank.for      5h reset epoch the ranker already ran for ("pending" = window not open yet)
//	scores.tsv    ID V I C R epoch why
//	fastfail      consecutive fast failures
//	curator.last  mtime = last curator run
//	last-tick     one line about the newest tick
//	runs/ID       finished runs of a task; ID.start epoch, ID.eff effort of the
//	              newest run, ID.effort escalation override, ID.wait parked on unit
//	autopilot.log
type State struct {
	Dir string
	Now func() time.Time
	Dry io.Writer // set = describe writes here instead of doing them
}

func (s State) path(name string) string { return filepath.Join(s.Dir, name) }

// Init creates the directory.
func (s State) Init() error {
	if s.Dry != nil {
		return nil
	}
	return os.MkdirAll(s.path("runs"), 0o755)
}

// LogPath is the event log.
func (s State) LogPath() string { return s.path("autopilot.log") }

// Get reads a file, trimmed ("" when missing).
func (s State) Get(name string) string {
	b, _ := os.ReadFile(s.path(name))
	return strings.TrimSpace(string(b))
}

// Int reads a number (def when missing or not a number).
func (s State) Int(name string, def int64) int64 {
	if n, err := strconv.ParseInt(s.Get(name), 10, 64); err == nil {
		return n
	}
	return def
}

// Has reports whether a file exists.
func (s State) Has(name string) bool { _, err := os.Stat(s.path(name)); return err == nil }

// ModTime of a file (zero when missing).
func (s State) ModTime(name string) time.Time {
	fi, err := os.Stat(s.path(name))
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

// Put replaces a file atomically.
func (s State) Put(name string, v any) error {
	if s.Dry != nil {
		fmt.Fprintf(s.Dry, "state   %s = %v\n", name, v)
		return nil
	}
	tmp := s.path(name) + ".tmp"
	if err := os.WriteFile(tmp, []byte(fmt.Sprintln(v)), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(name))
}

// Touch creates a flag file or renews its mtime.
func (s State) Touch(name string) error {
	if s.Dry != nil {
		fmt.Fprintf(s.Dry, "state   touch %s\n", name)
		return nil
	}
	f, err := os.OpenFile(s.path(name), os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	return os.Chtimes(s.path(name), s.Now(), s.Now())
}

// Remove deletes flag files (missing ones are fine).
func (s State) Remove(names ...string) error {
	var errs []error
	for _, n := range names {
		if s.Dry != nil {
			fmt.Fprintf(s.Dry, "state   rm %s\n", n)
			continue
		}
		if err := os.Remove(s.path(n)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Log appends one event.
func (s State) Log(format string, a ...any) {
	line := fmt.Sprintf(format, a...)
	if s.Dry != nil {
		fmt.Fprintf(s.Dry, "log     %s\n", line)
		return
	}
	f, err := os.OpenFile(s.LogPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", s.Now().Format(time.DateTime), line)
}

// Tail returns the last n log lines.
func (s State) Tail(n int) []string {
	f, err := os.Open(s.LogPath())
	if err != nil {
		return nil
	}
	defer f.Close()
	const window = 64 << 10
	if fi, err := f.Stat(); err == nil && fi.Size() > window {
		_, _ = f.Seek(-window, io.SeekEnd)
	}
	b, _ := io.ReadAll(f)
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	return lines[max(0, len(lines)-n):]
}

// lock takes flock(2) on name; ok is false when it is held and wait is false.
func (s State) lock(name string, wait bool) (release func(), ok bool, err error) {
	if s.Dry != nil {
		return func() {}, true, nil
	}
	f, err := os.OpenFile(s.path(name), os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, false, err
	}
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return func() { f.Close() }, true, nil
}
