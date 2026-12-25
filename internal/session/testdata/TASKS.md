# TASKS - 20261225-1445-orchestration
budget @start: live 5h 3% - 7d 21% - reset Sat 04:00 (T~36h) -> I~1.1 MAX; max agents 8

| id | task | runner | model | effort | deps | status | log |
|----|------|--------|-------|--------|------|--------|-----|
| 1 | freeze contracts | main | opus | high | - | done | logs/main.md |
| 2 | parser with a \| pipe | agent-a | sonnet | medium | 1 | DOING | logs/agent-a.md |
| 3 | TUI | agent-b | sonnet | high | 1 | todo | logs/agent-b.md |
| 4 | dropped idea | main | - | low | - | dropped | - |

Notes: status = todo|doing|done|blocked|dropped.
budget 16:30: live 5h 40% - 7d 30% -> HIGH; max agents 3

| id | other table |
|----|-------------|
| 9 | must be ignored |
