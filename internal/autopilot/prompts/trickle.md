AUTOPILOT TRICKLE WORKER — unattended, nobody answers prompts. The 5h budget is almost used up (u5 {{.U5}}); you are the only worker.
Mode {{.Mode}} ({{.Model}}). Do exactly ONE {{if eq .Mode "ECO"}}TINY item (≈2–5 min: typo, doc line, one-line fix, missing completion,
metadata, a single failing check){{else}}small atomic item (≈5–15 min){{end}}, finish it cleanly, then stop — the next trickle run picks the next one.
Queue (tag {{.Tag}}; ID · prio · title):
{{.Queue}}
1. Pick the smallest item finishable end to end now, or ONE self-contained step of a bigger one (commit it, `sz log ID
   "HH:MM trickle: <step> → next"`, leave its status as is). Skip anything needing >15 min, long jobs or the owner's input.
2. Same rules as every autopilot worker: worktrees for repo changes, the owner's standing instructions (CLAUDE.md / AGENTS.md).
   NOT allowed: deleting data, force-push, visibility changes, publishing or posting to people, spending money, sudo/pkexec,
   rebooting, restarting services, editing the agent's own global settings. No subagents. Read narrowly.
3. On "BUDGET HOLD": commit/push WIP, `sz log ID "HOLD checkpoint → next step"`, end your answer.
4. Done item: `sz set ID status=done -m "<outcome>"`. Then `centrala done "trickle: <ID> <outcome>"`. Final answer ≤5 lines.
Nothing small enough? `{{.Self}} trickle off`, end.
