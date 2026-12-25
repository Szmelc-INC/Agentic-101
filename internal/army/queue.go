package army

import (
	"strings"

	"github.com/Szmelc-INC/Agentic-101/internal/session"
)

// Item is a board row with its session.
type Item struct {
	Session string `json:"session"`
	session.Task
}

// Queue is the work derived from session boards.
type Queue struct {
	Waiting []Item `json:"waiting"` // todo rows whose deps are all done
	Gated   []Item `json:"gated"`   // todo rows with an unfinished dependency
	Running []Item `json:"running"` // doing rows whose runner is not "main"
}

// DeriveQueue reads every board under root (.sessions) and derives the queue.
func DeriveQueue(root string) (Queue, error) {
	ss, err := session.List(root)
	return FromSessions(ss), err
}

// FromSessions derives the queue. Deps are the ids in the deps cell (comma or
// space separated, "-" = none) and are looked up within the same board; an id
// that is missing or not done keeps the task gated.
func FromSessions(ss []session.Session) Queue {
	q := Queue{Waiting: []Item{}, Gated: []Item{}, Running: []Item{}}
	for _, s := range ss {
		done := map[string]bool{}
		for _, t := range s.Tasks {
			if t.Status == session.Done {
				done[t.ID] = true
			}
		}
		for _, t := range s.Tasks {
			it := Item{Session: s.ID, Task: t}
			switch t.Status {
			case session.Todo:
				if depsDone(t.Deps, done) {
					q.Waiting = append(q.Waiting, it)
				} else {
					q.Gated = append(q.Gated, it)
				}
			case session.Doing:
				if !strings.EqualFold(strings.TrimSpace(t.Runner), "main") {
					q.Running = append(q.Running, it)
				}
			}
		}
	}
	return q
}

func depsDone(deps string, done map[string]bool) bool {
	for _, d := range strings.FieldsFunc(deps, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		if d == "-" || d == "" {
			continue
		}
		if !done[d] {
			return false
		}
	}
	return true
}
