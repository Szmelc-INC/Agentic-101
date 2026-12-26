// Package zai reads the Z.ai GLM coding plan (used through the ZCode app).
// Z.ai has no documented quota endpoint, so the probe computes the credits
// spent on this machine from ZCode's local request log (opened read-only) with
// the published credit formula. Limit errors in the log are exact: they carry
// the reset time. No network, no tokens, no credentials.
package zai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/provider"
)

// Name is the registry name.
const Name = "zai"

// PlanVar selects the plan tier (lite, pro, max); the default is lite, the smallest.
const PlanVar = "ZAI_PLAN"

// account is the provider id of the coding plan in ZCode's log.
const account = "account:zai-individual-coding-plan"

const (
	fiveHours = 5 * time.Hour
	week      = 7 * 24 * time.Hour
	leanAt    = 0.9 // used fraction from which the plan counts as nearly spent
)

// plan holds the credit allowance of one tier (docs.z.ai/devpack/overview, 2026-12-26).
type plan struct{ fiveHour, weekly float64 }

var plans = map[string]plan{"lite": {2000, 10000}, "pro": {12000, 60000}, "max": {28000, 140000}}

// rate is credits per 10,000 tokens at peak hours.
type rate struct{ input, cached, output float64 }

var rates = map[string]rate{
	"GLM-5.4":       {4.6, 1.1, 16},
	"GLM-5.3":       {6.9, 1.7, 24},
	"GLM-5.3-Flash": {2.3, 0.56, 8},
}

// Z.ai dates (peak hours, reset times in errors) are in UTC+8.
var utc8 = time.FixedZone("UTC+8", 8*3600)

// GLM-5.3-Flash is half price in this period.
var (
	promoFrom = time.Date(2026, 11, 24, 0, 0, 0, 0, utc8)
	promoTo   = time.Date(2027, 2, 1, 0, 0, 0, 0, utc8)
)

func init() { provider.Register(Name, func() provider.Source { return New() }) }

// Source reads the local ZCode log.
type Source struct {
	DB     string // sqlite file, default ~/.zcode/cli/db/db.sqlite
	Getenv func(string) string
	Now    func() time.Time
}

// New returns the default Source.
func New() *Source { return &Source{} }

// Name implements provider.Source.
func (s *Source) Name() string { return Name }

// Kind returns the provider kind.
func (s *Source) Kind() string { return provider.KindSubscription }

// Documented returns the published allowance of the selected plan.
func (s *Source) Documented() []provider.Window {
	name, p, _ := s.plan()
	return []provider.Window{
		{Name: "5h", Used: -1, Origin: provider.OriginDocumented, Note: fmt.Sprintf("%.0f credits (%s plan)", p.fiveHour, name)},
		{Name: "7d", Used: -1, Origin: provider.OriginDocumented, Note: fmt.Sprintf("%.0f credits (%s plan)", p.weekly, name)},
	}
}

func (s *Source) plan() (string, plan, error) {
	getenv := s.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	name := strings.ToLower(strings.TrimSpace(getenv(PlanVar)))
	if name == "" {
		name = "lite"
	}
	if p, ok := plans[name]; ok {
		return name, p, nil
	}
	return "lite", plans["lite"], fmt.Errorf("$%s: unknown plan %q (lite, pro, max)", PlanVar, name)
}

// row is one model request of the log.
type row struct {
	At     int64  `json:"at"` // ms epoch
	Model  string `json:"model"`
	Status string `json:"status"`
	Input  int64  `json:"input"` // includes Cached
	Output int64  `json:"output"`
	Cached int64  `json:"cached"`
	Error  string `json:"error"`
}

func (r row) time() time.Time { return time.UnixMilli(r.At) }

// Probe implements provider.Source.
func (s *Source) Probe(ctx context.Context) (provider.Status, error) {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	st := provider.Status{Provider: Name, Kind: s.Kind(), State: provider.StateUnknown, At: now,
		Windows: s.Documented(), Source: "documented"}
	name, p, err := s.plan()
	if err != nil {
		st.Summary, st.Err = "bad $"+PlanVar, err.Error()
		return st, nil
	}
	db := s.DB
	if db == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return st, err
		}
		db = filepath.Join(home, ".zcode", "cli", "db", "db.sqlite")
	}
	if _, err := os.Stat(db); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			st.Summary = "no ZCode request log"
			return st, nil
		}
		return st, err
	}
	rows, err := readLog(ctx, db, now.Add(-2*week))
	if errors.Is(err, exec.ErrNotFound) {
		st.Summary = "sqlite3 not installed: no usage estimate"
		return st, nil
	}
	if err != nil { // the log is unreadable; the plan itself may be fine
		st.Summary, st.Err = "ZCode log unreadable", err.Error()
		return st, nil
	}
	if len(rows) == 0 {
		st.Summary = "no coding-plan requests in the ZCode log"
		return st, nil
	}
	evaluate(&st, rows, name, p, now)
	return st, nil
}

// readLog returns the plan's requests since the given time, oldest first, plus
// every older weekly-limit error (they anchor the weekly window).
func readLog(ctx context.Context, db string, since time.Time) ([]row, error) {
	q := fmt.Sprintf(`select started_at at, model_id model, status, input_tokens input, output_tokens output,
 cache_read_input_tokens cached, substr(coalesce(error_message,''),1,200) error
 from model_usage where provider_id='%s' and (started_at>=%d or error_message like '[1310]%%')
 order by started_at`, account, since.UnixMilli())
	cmd := exec.CommandContext(ctx, "sqlite3", "-init", os.DevNull, "-batch", "-readonly", "-json",
		"-cmd", ".timeout 2000", db, q)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("sqlite3: %w: %.200s", err, msg)
		}
		return nil, fmt.Errorf("sqlite3: %w", err)
	}
	if len(bytes.TrimSpace(out)) == 0 { // -json prints nothing for no rows
		return nil, nil
	}
	var rows []row
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, fmt.Errorf("sqlite3 output: %w", err)
	}
	return rows, nil
}

// credits is the published formula; requests outside peak hours cost half.
// Unknown models count at the highest input rate, so the estimate errs high.
func credits(r row) float64 {
	c, ok := rates[r.Model]
	if !ok {
		c = rates["GLM-5.3"]
	}
	t := r.time().In(utc8)
	f := 0.5
	if wd := t.Weekday(); wd != time.Saturday && wd != time.Sunday && t.Hour() >= 14 && t.Hour() < 18 {
		f = 1
	}
	if r.Model == "GLM-5.3-Flash" && !t.Before(promoFrom) && t.Before(promoTo) {
		f /= 2
	}
	fresh := max(r.Input-r.Cached, 0)
	return f * (float64(fresh)*c.input + float64(r.Cached)*c.cached + float64(r.Output)*c.output) / 10000
}

var limitRe = regexp.MustCompile(`^\[(1308|1310)\].*reset at (\d{4}-\d\d-\d\d \d\d:\d\d:\d\d)`)

// limitError parses a 5-hour (1308) or weekly (1310) limit error.
func limitError(msg string) (code string, reset time.Time, ok bool) {
	m := limitRe.FindStringSubmatch(msg)
	if m == nil {
		return "", time.Time{}, false
	}
	t, err := time.ParseInLocation(time.DateTime, m[2], utc8)
	return m[1], t, err == nil
}

// evaluate fills state and windows from the log (rows oldest first, not empty).
func evaluate(st *provider.Status, rows []row, name string, p plan, now time.Time) {
	var start5, end5, weekReset, block5, blockWeek time.Time
	for _, r := range rows {
		t := r.time()
		if code, reset, ok := limitError(r.Error); ok {
			if code == "1308" {
				start5, end5, block5 = reset.Add(-fiveHours), reset, reset
			} else {
				weekReset, blockWeek = reset, reset
			}
			continue
		}
		if r.Status != "completed" {
			continue
		}
		// The first request after a window opens the next one. So does one served
		// before the reset a 5-hour error announced: the quota was restored early.
		if !t.Before(end5) || t.Before(block5) {
			start5, end5 = t, t.Add(fiveHours)
		}
		block5, blockWeek = time.Time{}, time.Time{} // served again: no longer limited
	}
	if !now.Before(end5) {
		start5, end5 = now, time.Time{} // no open window
	}
	startWeek, weekNote := now.Add(-week), "last 7 days, reset unknown"
	if !weekReset.IsZero() {
		for !now.Before(weekReset) {
			weekReset = weekReset.Add(week)
		}
		startWeek, weekNote = weekReset.Add(-week), "reset from the last weekly-limit error"
	}
	var used5, usedWeek float64
	for _, r := range rows {
		if r.Status != "completed" {
			continue
		}
		t, c := r.time(), credits(r)
		if !t.Before(start5) {
			used5 += c
		}
		if !t.Before(startWeek) {
			usedWeek += c
		}
	}
	window := func(n string, used, limit float64, reset, block time.Time, note string) provider.Window {
		if now.Before(block) {
			return provider.Window{Name: n, Used: 1, ResetAt: block, Origin: provider.OriginMeasured, Note: "limit error from Z.ai"}
		}
		text := fmt.Sprintf("~%.0f of %.0f credits", used, limit)
		if note != "" {
			text += "; " + note
		}
		return provider.Window{Name: n, Used: min(used/limit, 1), ResetAt: reset, Origin: provider.OriginEstimated, Note: text}
	}
	st.Windows = []provider.Window{
		window("5h", used5, p.fiveHour, end5, block5, ""),
		window("7d", usedWeek, p.weekly, weekReset, blockWeek, weekNote),
	}
	st.Source = "zcode log"
	st.Summary = "GLM coding plan (" + name + "); this machine's ZCode requests only"
	st.State = provider.StateOK
	for _, w := range st.Windows {
		if w.Used >= leanAt && st.State == provider.StateOK {
			st.State = provider.StateLean
		}
		if w.Origin == provider.OriginMeasured {
			st.State = provider.StateLimited
		}
	}
	if last := rows[len(rows)-1]; strings.HasPrefix(last.Error, "[1309]") {
		st.State, st.Err = provider.StateDown, "coding plan expired (1309)"
	}
}
