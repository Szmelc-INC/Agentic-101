package route

import (
	"strings"
	"testing"
)

var levels = []string{Full, Normal, Lean, Finish, Pause}

func TestLevelOf(t *testing.T) {
	cases := []struct {
		tier string
		lean bool
		want string
	}{
		{"MAX", false, Full}, {"HIGH", false, Full}, {"NORMAL", false, Normal}, {"SLOW", false, Lean},
		{"MAX", true, Lean}, {"HIGH", true, Lean}, {"NORMAL", true, Lean}, {"SLOW", true, Lean},
		{"LEAN", false, Finish}, {"LEAN", true, Finish}, {"PAUSE", false, Pause}, {"PAUSE", true, Pause},
		{"", false, Normal}, {"WHAT", false, Normal},
	}
	for _, c := range cases {
		if got := LevelOf(c.tier, c.lean); got != c.want {
			t.Errorf("LevelOf(%q, %v) = %q, want %q", c.tier, c.lean, got, c.want)
		}
	}
}

// The golden table: the target of every job at every level (items 0).
func TestDecideGolden(t *testing.T) {
	want := map[string]string{
		Full:   "private claude long claude claude wrapi claude claude",
		Normal: "private bulk long reason quick wrapi claude claude",
		Lean:   "private bulk long reason quick wrapi reason claude",
		Finish: "private bulk long reason quick wrapi reason claude",
		Pause:  "private bulk wait wait wait wait wait wait",
	}
	for _, l := range levels {
		var got []string
		for _, h := range Table(l, 0) {
			got = append(got, h.Target())
		}
		if g := strings.Join(got, " "); g != want[l] {
			t.Errorf("%s:\n got %s\nwant %s", l, g, want[l])
		}
	}
}

// Private data must never reach Claude or WRAPI, at any level or size.
func TestPrivateNeverLeaves(t *testing.T) {
	for _, l := range levels {
		for _, n := range []int{0, 10, 100, 5000} {
			h := Decide(l, "private", n)
			if h.Runner != Szr || h.Route != "private" || !strings.HasPrefix(h.Cmd, "szr exec -m private ") {
				t.Errorf("%s/%d: private routed to %+v", l, n, h)
			}
		}
	}
}

func TestItems(t *testing.T) {
	if h := Decide(Full, "bulk", BulkInline); h.Runner != Claude {
		t.Errorf("full bulk at the threshold: %+v", h)
	}
	if h := Decide(Full, "bulk", BulkInline+1); h.Route != "bulk" {
		t.Errorf("full bulk over the threshold: %+v", h)
	}
	if h := Decide(Full, "quick", 200); h.Route != "quick" {
		t.Errorf("full quick over the threshold: %+v", h)
	}
	if h := Decide(Normal, "bulk", ManyItems+1); !strings.Contains(h.Why, "army plan") {
		t.Errorf("many items: no packing note: %q", h.Why)
	}
	if h := Decide(Normal, "code", ManyItems+1); strings.Contains(h.Why, "army plan") {
		t.Errorf("packing note on a Claude job: %q", h.Why)
	}
}

func TestResolve(t *testing.T) {
	for in, want := range map[string]string{"bulk": "bulk", "Summarise": "bulk", " review ": "decide",
		"draft": "code", "second-opinion": "reason", "PRIVATE": "private"} {
		if got, err := Resolve(in); err != nil || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := Resolve("nope"); err == nil || !strings.Contains(err.Error(), "private, bulk") {
		t.Errorf("unknown job: %v", err)
	}
	for _, a := range aliases {
		if _, err := Resolve(a); err != nil {
			t.Errorf("alias target %q is not a job", a)
		}
	}
}

func TestLineAndKeeps(t *testing.T) {
	h := Decide(Normal, "bulk", 0)
	if got := h.Line(); !strings.HasPrefix(got, `bulk · szr exec -m bulk -q -f FILE "…" · normal: `) {
		t.Errorf("line: %q", got)
	}
	if got := Decide(Full, "decide", 0).Line(); !strings.HasPrefix(got, "claude · full: ") {
		t.Errorf("claude line: %q", got)
	}
	seen := map[string]bool{}
	for _, l := range levels {
		k := Keeps(l)
		if k == "" || seen[k] {
			t.Errorf("Keeps(%s) empty or duplicate: %q", l, k)
		}
		seen[k] = true
	}
}
