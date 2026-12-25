package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	f, err := os.Open("testdata/TASKS.md")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	if b.Title != "TASKS - 20261225-1445-orchestration" || len(b.Budget) != 2 || len(b.Tasks) != 4 {
		t.Fatalf("board: %+v", b)
	}
	want := []Task{
		{ID: "1", Task: "freeze contracts", Runner: "main", Model: "opus", Effort: "high", Deps: "-", Status: "done", Log: "logs/main.md"},
		{ID: "2", Task: "parser with a | pipe", Runner: "agent-a", Model: "sonnet", Effort: "medium", Deps: "1", Status: "doing", Log: "logs/agent-a.md"},
	}
	for i, w := range want {
		if b.Tasks[i] != w {
			t.Errorf("task %d: %+v want %+v", i, b.Tasks[i], w)
		}
	}
}

func TestStatusWord(t *testing.T) {
	for in, want := range map[string]string{"done (PR #13)": "done", "Blocked: Q-0016": "blocked", " DOING ": "doing", "": "", "todo,later": "todo"} {
		if got := statusWord(in); got != want {
			t.Errorf("%q: %q want %q", in, got, want)
		}
	}
}

func TestParseColumnOrder(t *testing.T) {
	b, _ := Parse(strings.NewReader("| status | ID | task | extra |\n|---|---|---|---|\n| todo | a | x | y |\n"))
	if len(b.Tasks) != 1 || b.Tasks[0] != (Task{ID: "a", Task: "x", Status: "todo"}) {
		t.Fatalf("%+v", b.Tasks)
	}
}

func TestState(t *testing.T) {
	cases := []struct {
		c    map[string]int
		want string
	}{
		{map[string]int{}, "empty"},
		{map[string]int{Done: 2, Doing: 1, Todo: 3}, Doing},
		{map[string]int{Done: 2, Blocked: 1, Todo: 3}, Blocked},
		{map[string]int{Done: 2, Todo: 1}, Todo},
		{map[string]int{Done: 2, Dropped: 1}, Done},
	}
	for _, c := range cases {
		if got := State(c.c); got != c.want {
			t.Errorf("%v: %s want %s", c.c, got, c.want)
		}
	}
}

func TestList(t *testing.T) {
	root := t.TempDir()
	b, _ := os.ReadFile("testdata/TASKS.md")
	for _, id := range []string{"20261224-0900-older", "20261225-1445-orchestration"} {
		d := filepath.Join(root, Dir, id)
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "TASKS.md"), b, 0o644)
	}
	os.MkdirAll(filepath.Join(root, Dir, "no-board"), 0o755)
	os.WriteFile(filepath.Join(root, Dir, "GOALS.md"), []byte("# GOALS"), 0o644)
	ss, err := List(root)
	if err != nil || len(ss) != 2 {
		t.Fatalf("%v %d", err, len(ss))
	}
	s := ss[0]
	if s.ID != "20261225-1445-orchestration" || s.Slug != "orchestration" || s.State != Doing || s.Counts[Todo] != 1 {
		t.Fatalf("%+v", s)
	}
	if ss, err := List(t.TempDir()); err != nil || ss != nil {
		t.Fatalf("missing dir: %v %v", ss, err)
	}
}
