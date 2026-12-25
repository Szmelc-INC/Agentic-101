package snapshot

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Szmelc-INC/Agentic-101/internal/harness"
)

// Diff status values.
const (
	Added   = "added"
	Removed = "removed"
	Changed = "changed"
)

// MaxTextDiff is the largest file (bytes) that gets a unified text diff.
const MaxTextDiff = 64 << 10

// Side is one side of a diff: the live config or a stored set.
type Side struct {
	Name    string
	Entries map[string]Entry
	read    func(rel string) ([]byte, error)
}

// LiveSide hashes the live config set of h.
func LiveSide(h harness.Harness) (Side, error) {
	home, err := harness.Home()
	if err != nil {
		return Side{}, err
	}
	files, err := h.Files(home)
	if err != nil {
		return Side{}, err
	}
	s := Side{Name: Live, Entries: map[string]Entry{}, read: func(rel string) ([]byte, error) {
		return os.ReadFile(filepath.Join(home, filepath.FromSlash(rel)))
	}}
	for _, f := range files {
		e := Entry{Path: f.Rel, Mode: Mode(f.Mode.Perm()), Link: f.Link}
		if !f.IsLink() {
			b, err := os.ReadFile(f.Abs)
			if err != nil {
				return Side{}, err
			}
			e.SHA256, e.Size = HashBytes(b), int64(len(b))
		}
		s.Entries[f.Rel] = e
	}
	return s, nil
}

// StoredSide is a stored set as a diff side.
func StoredSide(name string, s Snapshot) Side {
	side := Side{Name: name, Entries: map[string]Entry{}, read: func(rel string) ([]byte, error) {
		return os.ReadFile(s.FilePath(rel))
	}}
	for _, e := range s.Entries {
		side.Entries[e.Path] = e
	}
	return side
}

// SideFor resolves "live", "latest" or a snapshot id of h.
func SideFor(h harness.Harness, ref string) (Side, error) {
	if ref == "" || ref == Live {
		return LiveSide(h)
	}
	s, err := Load(h, ref)
	if err != nil {
		return Side{}, err
	}
	return StoredSide(s.ID, s), nil
}

// Change is one differing path (added = only in B, removed = only in A).
type Change struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	What   string `json:"what,omitempty"` // content, mode, link, type
	A      *Entry `json:"a,omitempty"`
	B      *Entry `json:"b,omitempty"`
	Diff   string `json:"diff,omitempty"` // unified diff of small text files, secrets redacted
	Note   string `json:"note,omitempty"`
}

// DiffResult compares A (old) to B (new).
type DiffResult struct {
	Harness   string   `json:"harness"`
	A         string   `json:"a"`
	B         string   `json:"b"`
	Changes   []Change `json:"changes"`
	Unchanged int      `json:"unchanged"`
}

// Count returns added, removed, changed.
func (d DiffResult) Count() (add, rm, ch int) {
	for _, c := range d.Changes {
		switch c.Status {
		case Added:
			add++
		case Removed:
			rm++
		default:
			ch++
		}
	}
	return
}

// Diff compares two refs of h ("live", "latest" or snapshot ids).
func Diff(h harness.Harness, a, b string) (DiffResult, error) {
	sa, err := SideFor(h, a)
	if err != nil {
		return DiffResult{}, err
	}
	sb, err := SideFor(h, b)
	if err != nil {
		return DiffResult{}, err
	}
	return Compare(h.Name, sa, sb), nil
}

// Compare diffs two sides.
func Compare(harnessName string, a, b Side) DiffResult {
	r := DiffResult{Harness: harnessName, A: a.Name, B: b.Name, Changes: []Change{}}
	paths := map[string]bool{}
	for p := range a.Entries {
		paths[p] = true
	}
	for p := range b.Entries {
		paths[p] = true
	}
	keys := make([]string, 0, len(paths))
	for p := range paths {
		keys = append(keys, p)
	}
	sort.Strings(keys)
	for _, p := range keys {
		ea, inA := a.Entries[p]
		eb, inB := b.Entries[p]
		switch {
		case !inA:
			r.Changes = append(r.Changes, Change{Path: p, Status: Added, B: &eb})
		case !inB:
			r.Changes = append(r.Changes, Change{Path: p, Status: Removed, A: &ea})
		case ea == eb:
			r.Unchanged++
		default:
			c := Change{Path: p, Status: Changed, A: &ea, B: &eb}
			switch {
			case (ea.Link == "") != (eb.Link == ""):
				c.What = "type"
			case ea.Link != "":
				c.What = "link"
			case ea.SHA256 == eb.SHA256:
				c.What = "mode"
			default:
				c.What = "content"
				c.Diff, c.Note = textDiff(p, a, b)
			}
			r.Changes = append(r.Changes, c)
		}
	}
	return r
}

func textDiff(p string, a, b Side) (string, string) {
	ba, err := a.read(p)
	if err != nil {
		return "", err.Error()
	}
	bb, err := b.read(p)
	if err != nil {
		return "", err.Error()
	}
	if !IsText(ba) || !IsText(bb) {
		return "", "binary or larger than 64 KiB: no text diff"
	}
	ra, rb := Redact(string(ba)), Redact(string(bb))
	if ra == rb {
		return "", "only redacted values differ"
	}
	return Unified("a/"+p, "b/"+p, ra, rb, 3), ""
}

// IsText reports whether b is small UTF-8 text without NUL bytes.
func IsText(b []byte) bool {
	return len(b) <= MaxTextDiff && utf8.Valid(b) && !bytes.Contains(b, []byte{0})
}

var (
	reJSONSecret = regexp.MustCompile(`(?i)("[^"\n]*(?:api[_-]?key|apikey|token|secret|passw|credential|private[_-]?key|access[_-]?key|authorization|bearer|cookie)[^"\n]*"\s*:\s*)"([^"\n]*)"`)
	reEnvSecret  = regexp.MustCompile(`(?m)^(\s*(?:export\s+)?(?:[A-Z0-9_]*(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD)[A-Z0-9_]*|[a-z0-9_]*(?:api_?key|token|secret|password)[a-z0-9_]*)\s*[=:]\s*)(\S.*)$`)
	reBareSecret = regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9_-]{20,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[abpr]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{30,})`)
	reDigits     = regexp.MustCompile(`^[0-9]*$`)
)

// Redacted replaces secret values in displayed text.
const Redacted = "<redacted>"

// Redact hides secret-looking values (JSON keys and env assignments named
// like keys/tokens/secrets, and well-known token shapes) in text meant for
// display. Stored files are never modified.
func Redact(s string) string {
	s = reJSONSecret.ReplaceAllStringFunc(s, func(m string) string {
		sm := reJSONSecret.FindStringSubmatch(m)
		if reDigits.MatchString(sm[2]) || sm[2] == "true" || sm[2] == "false" {
			return m
		}
		return sm[1] + `"` + Redacted + `"`
	})
	s = reEnvSecret.ReplaceAllString(s, "${1}"+Redacted)
	return reBareSecret.ReplaceAllString(s, Redacted)
}

type op struct {
	k byte // ' ', '-', '+'
	s string
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// lineOps is a line diff: common prefix/suffix trimmed, LCS on the middle
// (capped; past the cap the middle is shown as removed then added).
func lineOps(a, b []string) []op {
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	var ops []op
	for _, l := range a[:p] {
		ops = append(ops, op{' ', l})
	}
	am, bm := a[p:len(a)-s], b[p:len(b)-s]
	n, m := len(am), len(bm)
	if n > 0 && m > 0 && (n+1)*(m+1) <= 1<<21 {
		w := m + 1
		t := make([]int32, (n+1)*w)
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if am[i] == bm[j] {
					t[i*w+j] = t[(i+1)*w+j+1] + 1
				} else {
					t[i*w+j] = max(t[(i+1)*w+j], t[i*w+j+1])
				}
			}
		}
		i, j := 0, 0
		for i < n && j < m {
			switch {
			case am[i] == bm[j]:
				ops = append(ops, op{' ', am[i]})
				i++
				j++
			case t[(i+1)*w+j] >= t[i*w+j+1]:
				ops = append(ops, op{'-', am[i]})
				i++
			default:
				ops = append(ops, op{'+', bm[j]})
				j++
			}
		}
		am, bm = am[i:], bm[j:]
	}
	for _, l := range am {
		ops = append(ops, op{'-', l})
	}
	for _, l := range bm {
		ops = append(ops, op{'+', l})
	}
	for _, l := range a[len(a)-s:] {
		ops = append(ops, op{' ', l})
	}
	return ops
}

// Unified renders a unified diff of a and b with ctx context lines ("" when equal).
func Unified(nameA, nameB, a, b string, ctx int) string {
	ops := lineOps(splitLines(a), splitLines(b))
	aBefore := make([]int, len(ops)+1)
	bBefore := make([]int, len(ops)+1)
	for i, o := range ops {
		aBefore[i+1], bBefore[i+1] = aBefore[i], bBefore[i]
		if o.k != '+' {
			aBefore[i+1]++
		}
		if o.k != '-' {
			bBefore[i+1]++
		}
	}
	var out strings.Builder
	for i := 0; i < len(ops); {
		for i < len(ops) && ops[i].k == ' ' {
			i++
		}
		if i == len(ops) {
			break
		}
		end := i
		for j := end + 1; j < len(ops); j++ {
			if ops[j].k == ' ' {
				continue
			}
			if j-end-1 > 2*ctx {
				break
			}
			end = j
		}
		start, stop := max(0, i-ctx), min(len(ops), end+1+ctx)
		if out.Len() == 0 {
			fmt.Fprintf(&out, "--- %s\n+++ %s\n", nameA, nameB)
		}
		al, bl := aBefore[stop]-aBefore[start], bBefore[stop]-bBefore[start]
		as, bs := aBefore[start]+1, bBefore[start]+1
		if al == 0 {
			as--
		}
		if bl == 0 {
			bs--
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", as, al, bs, bl)
		for _, o := range ops[start:stop] {
			out.WriteByte(o.k)
			out.WriteString(o.s)
			out.WriteByte('\n')
		}
		i = stop
	}
	return out.String()
}
