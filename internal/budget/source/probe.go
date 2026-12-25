package source

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/calc"
)

// ProbeArgs is the request the probe sends: the cheapest model, no tools, no
// settings (so no hooks or statusline run), no session file.
var ProbeArgs = []string{"-p", "ok", "--model", "haiku", "--output-format", "stream-json",
	"--verbose", "--tools", "", "--setting-sources", "", "--no-session-persistence"}

// Runner executes name with args in dir and returns stdout.
type Runner func(ctx context.Context, dir, name string, args ...string) ([]byte, error)

// ExecRunner runs the real command.
func ExecRunner(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := bytes.TrimSpace(stderr.Bytes())
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return out, fmt.Errorf("%s: %w %s", name, err, msg)
	}
	return out, nil
}

// ProbeSource asks the API for the live windows.
type ProbeSource struct {
	Cmd     string        // claude binary
	Dir     string        // working directory for the request
	Cache   string        // cache file ("" = no cache)
	TTL     time.Duration // cache lifetime
	Timeout time.Duration // request timeout (default 90s)
	Run     Runner        // nil = ExecRunner
}

// Name implements Source.
func (p *ProbeSource) Name() string { return Probe }

// cacheEntry is the on-disk cache; same shape as the budget-plan prototype.
type cacheEntry struct {
	Src string  `json:"src"`
	T   float64 `json:"t"`
	U5  float64 `json:"u5"`
	R5  int64   `json:"r5"`
	U7  float64 `json:"u7"`
	R7  int64   `json:"r7"`
}

// Read implements Source.
func (p *ProbeSource) Read(ctx context.Context, now time.Time, fresh bool) (calc.Reading, error) {
	if !fresh && p.Cache != "" && p.TTL > 0 {
		if r, ok := p.cached(now); ok {
			return r, nil
		}
	}
	run := p.Run
	if run == nil {
		run = ExecRunner
	}
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	cmd := p.Cmd
	if cmd == "" {
		cmd = "claude"
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := run(ctx, p.Dir, cmd, ProbeArgs...)
	r, perr := Parse(bytes.NewReader(out), now)
	if perr != nil {
		if err != nil {
			return r, err
		}
		return r, perr
	}
	if p.Cache != "" {
		_ = p.save(r) // a cache write failure is not worth failing the reading
	}
	return r, nil
}

func (p *ProbeSource) cached(now time.Time) (calc.Reading, bool) {
	return readCache(p.Cache, p.TTL, now, "live")
}

// save writes the cache atomically.
func (p *ProbeSource) save(r calc.Reading) error { return writeCache(p.Cache, r) }

// readCache returns the cached reading at path when younger than ttl.
// defSrc fills an empty Src (old cache files).
func readCache(path string, ttl time.Duration, now time.Time, defSrc string) (calc.Reading, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return calc.Reading{}, false
	}
	var c cacheEntry
	if json.Unmarshal(b, &c) != nil || c.T <= 0 {
		return calc.Reading{}, false
	}
	at := fromFloat(c.T)
	if now.Sub(at) >= ttl || now.Before(at.Add(-time.Minute)) {
		return calc.Reading{}, false
	}
	src := c.Src
	if src == "" {
		src = defSrc
	}
	return calc.Reading{Src: src, At: at, Cached: true, U5: c.U5, R5: time.Unix(c.R5, 0),
		U7: c.U7, R7: time.Unix(c.R7, 0)}, true
}

// writeCache writes r to path atomically (temp file + rename).
func writeCache(path string, r calc.Reading) error {
	b, err := json.Marshal(cacheEntry{Src: r.Src, T: float64(r.At.UnixNano()) / 1e9,
		U5: r.U5, R5: r.R5.Unix(), U7: r.U7, R7: r.R7.Unix()})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".cache-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func fromFloat(s float64) time.Time {
	sec, frac := math.Modf(s)
	return time.Unix(int64(sec), int64(frac*1e9))
}

// window is one entry of rate_limit_info.unifiedWindows.
type window struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    *int64   `json:"resetsAt"`
	Status      string   `json:"status"`
}

type event struct {
	Type          string `json:"type"`
	RateLimitInfo *struct {
		UnifiedWindows map[string]window `json:"unifiedWindows"`
	} `json:"rate_limit_info"`
}

// ErrNoEvent means the output had no usable rate_limit_event.
var ErrNoEvent = errors.New("no rate_limit_event in probe output")

// Parse reads `claude --output-format stream-json` output and returns the
// windows of the first rate_limit_event with both five_hour and seven_day.
// Non-JSON lines and other events are skipped.
func Parse(r io.Reader, now time.Time) (calc.Reading, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var ev event
		if json.Unmarshal(line, &ev) != nil || ev.Type != "rate_limit_event" || ev.RateLimitInfo == nil {
			continue
		}
		w5, ok5 := ev.RateLimitInfo.UnifiedWindows["five_hour"]
		w7, ok7 := ev.RateLimitInfo.UnifiedWindows["seven_day"]
		if !ok5 || !ok7 || w5.Utilization == nil || w7.Utilization == nil || w5.ResetsAt == nil || w7.ResetsAt == nil {
			continue
		}
		return calc.Reading{Src: "live", At: now,
			U5: *w5.Utilization, R5: time.Unix(*w5.ResetsAt, 0),
			U7: *w7.Utilization, R7: time.Unix(*w7.ResetsAt, 0)}, nil
	}
	if err := sc.Err(); err != nil {
		return calc.Reading{}, err
	}
	return calc.Reading{}, ErrNoEvent
}
