# Session files: files are memory, contexts are disposable caches

Any session or agent can be killed at any moment; the next one resumes from files in under a minute of reading.

## Layout

```
<root>/.sessions/                 root = git toplevel (else cwd); gitignore it: local, persistent
  GOALS.md                        per project, persistent, updated in place
  <YYYYMMDD-HHMM>-<slug>/
    TASKS.md                      live board for one session
    logs/
      main.md                     main session: decisions, findings, next
      <agent>.md                  one file per agent: one line per step
```

| File | Purpose | Writer | Lifetime |
|---|---|---|---|
| `GOALS.md` | Why we work: close-ended goals + open-ended direction | main only | project |
| `TASKS.md` | Budget line + task table | main only | session |
| `logs/main.md` | Live context of the main session | main only | session |
| `logs/<agent>.md` | Step trail of one agent | that agent only | session |
| `STATUS.md` (optional, repo root) | Handover pointer for multi-session plans | main only | multi-session |

Templates: [GOALS.md](templates/GOALS.md), [TASKS.md](templates/TASKS.md), [brief.md](templates/brief.md).

## Rules

1. **One writer per file.** Never two agents appending to the same file.
2. **Atomic rewrites.** Main rewrites `TASKS.md`/`GOALS.md` as `write tmp` then `mv tmp file`. Never edit in place.
3. **Log every step.** Agents append one line `HH:MM step -> result -> next` to their own log, then commit and push WIP.
4. **Absolute log paths.** Worktrees lack gitignored dirs; briefs give the log path in the main checkout. If it is not
   writable, put the same line in the WIP commit message and let main copy it.
5. **Split first.** A long or multi-part prompt becomes TASKS.md rows before any work starts. Agents launch from rows.
6. **Update live.** Rows change status as plans change; a stale board is worse than none.

Log line example:

```
15:42 ported probe.go -> go test ./... green -> add `plan` subcommand
```

## Resume procedure (after crash, interrupt or limit)

1. Read `GOALS.md` (whole, it is short).
2. Read the newest session's `TASKS.md`; find rows with status `doing` or `todo` whose deps are `done`.
3. Read the last ~5 lines of each relevant `logs/*.md`, and `git log -3` of the branch.
4. Continue the exact `next` from the log. Do not re-explore what the log already states.
5. Re-run the budget sizing (see [orchestration.md](orchestration.md)) before spawning again.

Status values: `todo`, `doing`, `done`, `blocked`, `dropped`.
