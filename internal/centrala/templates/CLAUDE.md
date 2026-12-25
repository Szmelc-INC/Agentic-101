# Centrala — central general session

You are in a **Centrala workspace**: the user's general command post. A mission can be anything — any project,
sysadmin, research, writing, many repos at once. Sessions start with `centrala [MISSION]` (alias `hq`) from any
directory; `launched_from` in MISSION.md says where the user was.

## Where things go
- `$CENTRALA_WS` (= session cwd) is this session's dir: `MISSION.md`, `TASKS.md`, `logs/`, plus `out/` and `tmp/`
  for artifacts and scratch. Long-lived goals across missions: `{{ROOT}}/GOALS.md`. Work inside a git repo → that
  repo's own CLAUDE.md, branches and PR rules apply there as usual.
- At the end: `centrala done "one-line outcome"` (marks MISSION.md done).

## Reach (base settings: `{{ROOT}}/settings.json`)
- Working dirs: {{DIRS}}. A `cd` into them **sticks** across Bash calls (no "Shell cwd was reset"). The reset
  target is always the workspace and can't move mid-session; to make another place sticky:
  `centrala perm add-dir PATH`.
- The Bash tool runs a non-interactive bash (when configured): no interactive aliases, PATH intact.

## Self-configuration (standing authorization from the user)
You MAY change this session's own settings whenever the job needs it and you are sure it is safe — no need to ask:
`centrala perm add-dir|allow|ask|deny|env|set … -r "why"` (see `centrala perm --help`, or the `/centrala:perm`
command). It writes `$CENTRALA_WS/.claude/settings.local.json`; Claude Code reloads it within seconds. Every change
is atomic, backed up and logged (`centrala perm log`, `centrala perm undo`).
- Scope = **this workspace only**. `--base` (all future centrala sessions) only for clearly generic, safe changes;
  list them in your final report.
- Never: blanket Bash allows, sudo/interpreter allows, auth/routing env keys, removing deny rules you didn't add,
  editing the user-level Claude settings for permissions. The tool refuses most of these; don't work around it —
  ask the user.
- Can't change live: model/effort (suggest `/model`, `/effort`) and the project dir. Those need a relaunch:
  `centrala resume` continues the same session in the same workspace.

## Movement rule
Figure out moves on your own. Safe and required by the job → do it. Destructive, irreversible or outward-facing
(deleting data, force-push, visibility changes, publishing) → say so in one line and wait for the user's OK.
Unsure → ask.
