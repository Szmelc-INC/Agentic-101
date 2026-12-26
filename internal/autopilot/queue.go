package autopilot

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Score is the ranker's judgement of one task, 1..5 each.
type Score struct {
	V  int   `json:"V"` // end-to-end value
	I  int   `json:"I"` // interface/contract stability it locks in
	C  int   `json:"C"` // context and time cost
	R  int   `json:"R"` // rework risk
	At int64 `json:"scored"`
}

// Item is a queued task with its rank: score = U·V·I / (C·R), where U (1..5)
// is 1 + the number of open tasks depending on it.
type Item struct {
	Task
	U int `json:"U"`
	Score
	Rank float64 `json:"score"`
	Tier int     `json:"tier"` // 0 = has a top tag
}

var taskID = regexp.MustCompile(`^[A-Z]-[0-9]+$`)

// scores reads scores.tsv; the last line of a task wins, broken lines are skipped.
func (s State) scores() map[string]Score {
	out := map[string]Score{}
	b, _ := os.ReadFile(s.path("scores.tsv"))
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, "\t")
		if len(f) < 6 {
			continue
		}
		var n [5]int64
		bad := false
		for i := range n {
			v, err := strconv.ParseInt(f[i+1], 10, 64)
			n[i], bad = v, bad || err != nil
		}
		if !bad {
			out[f[0]] = Score{V: int(n[0]), I: int(n[1]), C: int(n[2]), R: int(n[3]), At: n[4]}
		}
	}
	return out
}

// SetScore stores one score in scores.tsv.
func (s State) SetScore(id string, v Score, why string) error {
	if !taskID.MatchString(id) {
		return fmt.Errorf("bad task id %q (want e.g. T-0042)", id)
	}
	for _, n := range []int{v.V, v.I, v.C, v.R} {
		if n < 1 || n > 5 {
			return errors.New("V I C R must be 1-5")
		}
	}
	release, _, err := s.lock("scores.lock", true)
	if err != nil {
		return err
	}
	defer release()
	b, err := os.ReadFile(s.path("scores.tsv"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err // never replace scores that could not be read
	}
	var out strings.Builder
	for _, l := range strings.Split(string(b), "\n") {
		if l != "" && !strings.HasPrefix(l, id+"\t") {
			out.WriteString(l + "\n")
		}
	}
	why = strings.NewReplacer("\t", " ", "\n", " ").Replace(why)
	fmt.Fprintf(&out, "%s\t%d\t%d\t%d\t%d\t%d\t%s", id, v.V, v.I, v.C, v.R, s.Now().Unix(), why)
	if err := s.Put("scores.tsv", out.String()); err != nil {
		return err
	}
	s.Log("score %s V%d I%d C%d R%d %s", id, v.V, v.I, v.C, v.R, why)
	return nil
}

// Rank builds the queue: tagged tasks that can run now, best first. Order:
// resumed (doing) → top tier → rank → prio → source order. all also keeps
// tasks whose deps are still open.
func (c Config) Rank(tasks []Task, scores map[string]Score, all bool) []Item {
	done, wanted := map[string]bool{}, map[string]int{}
	for _, t := range tasks {
		if t.Status == "done" || (t.Kind == "q" && t.Status == "answered") {
			done[t.ID] = true
		}
		if t.Status != "done" && t.Status != "dropped" {
			for _, d := range t.Deps {
				wanted[d]++
			}
		}
	}
	var out []Item
	for _, t := range tasks {
		open := t.Status == "todo" || t.Status == "inbox" || (t.Status == "doing" && t.Assignee == c.Assignee)
		if t.Kind != "task" || !open || !slices.Contains(t.Tags, c.Tag) {
			continue
		}
		if !all && slices.ContainsFunc(t.Deps, func(d string) bool { return !done[d] }) {
			continue
		}
		it := Item{Task: t, U: min(1+wanted[t.ID], 5), Tier: 1}
		if s, ok := scores[t.ID]; ok {
			it.Score = s
		} else {
			d := prioValue(t.Prio)
			it.Score = Score{V: d, I: d, C: 3, R: 3}
		}
		if slices.ContainsFunc(t.Tags, func(g string) bool { return slices.Contains(c.TopTags, g) }) {
			it.Tier = 0
		}
		it.Rank = math.Round(float64(it.U*it.V*it.I)/float64(max(it.C*it.R, 1))*100) / 100
		out = append(out, it)
	}
	resumed := func(i Item) int {
		if i.Status == "doing" {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(a, b Item) int {
		return cmp.Or(cmp.Compare(resumed(a), resumed(b)), cmp.Compare(a.Tier, b.Tier),
			cmp.Compare(b.Rank, a.Rank), cmp.Compare(a.Prio, b.Prio))
	})
	return out
}

func prioValue(p string) int {
	switch p {
	case "P0":
		return 4
	case "P1":
		return 3
	case "P3":
		return 1
	}
	return 2
}

// unblock is one blocked task whose questions are all answered.
type unblock struct {
	id        string
	deps      []string // left after dropping the questions
	questions []string
}

func (c Config) answered(tasks []Task) []unblock {
	ans := map[string]bool{}
	for _, t := range tasks {
		if t.Kind == "q" && t.Status == "answered" {
			ans[t.ID] = true
		}
	}
	var out []unblock
	for _, t := range tasks {
		if t.Kind != "task" || t.Status != "blocked" || !slices.Contains(t.Tags, c.Tag) {
			continue
		}
		u, ok := unblock{id: t.ID}, true
		for _, d := range t.Deps {
			if strings.HasPrefix(d, "Q-") {
				u.questions = append(u.questions, d)
				ok = ok && ans[d]
			} else {
				u.deps = append(u.deps, d)
			}
		}
		if ok && len(u.questions) > 0 {
			out = append(out, u)
		}
	}
	return out
}
