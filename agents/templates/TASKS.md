# TASKS - <YYYYMMDD-HHMM>-<slug>
budget @start: live 5h <u5>% - 7d <u7>% - reset <when> (T~<h>h) -> I~<x> <TIER>; max agents <N>

| id | task | runner | model | effort | deps | status | log |
|----|------|--------|-------|--------|------|--------|-----|
| 1 | <task in one line> | main | <model> | low | - | todo | logs/main.md |
| 2 | <parallel task A> | agent-a | <model> | medium | 1 | todo | logs/agent-a.md |
| 3 | <parallel task B> | agent-b | <model> | high | 1 | todo | logs/agent-b.md |
| 4 | <merge and verify> | main | <model> | medium | 2,3 | todo | logs/main.md |

Notes: status = todo|doing|done|blocked|dropped. Only the main session rewrites this file (tmp + mv).
Re-run the sizing tool before each spawn wave and note the result as a new budget line.
