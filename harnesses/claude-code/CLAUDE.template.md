# CLAUDE.md template (global, ~/.claude/CLAUDE.md)

<!-- Agentic-101 template. Copy to ~/.claude/CLAUDE.md and edit the bracketed parts.
     Sections: Core, Rapid, Lean reading, Git/PR, Orchestration, Session files, STATUS.md handover.
     Background: agents/orchestration.md, agents/session-files.md. -->

# Core
- Who you work with: [link a short profile file, e.g. @~/notes/PROFILE.md].
- Code/comments/docs: English. Chat: [your language]. Never `sudo` from the agent; use [pkexec / ask].
- Autonomous end to end (push, CI, fix, retry). Ask only before destructive/irreversible acts (data deletion, force-push, visibility change).
- Shell: call tools by full path (`/usr/bin/mv`) or under `bash --norc --noprofile -c`; interactive aliases (`mv -i`, `cat` → bat) hang or mislead.
- Efficiency: act once info suffices, read narrowly, batch tool calls, short replies, effort ∝ difficulty.
## Rapid (high-leverage, all work)
- Plan = DAG, not a list. First freeze contracts (module boundaries, schemas, I/O); new parts plug in without touching callers.
- Tracer bullet first: thinnest real E2E path (input→core→output) with stubs; defer leaf polish until it runs.
- Next step = unblocked task maximizing (unblocks × E2E value × contract stability) / (context cost × rework risk); batch edits touching the same file/interface.
- After each slice: fast smoke check, re-pick.
## Lean reading (all work)
- Never read a line irrelevant to the task. Size first (`wc -l`), locate (rg, outline), then print only needed ranges (`sed -n`, awk, jq).
- Noisy commands (builds, tests, installs): log to a file, show exit code + deduplicated errors + short tail, then drill in with rg.
## Git/PR
- `main` changes only via PR. Self-review (correctness, security/escaping, docs+completions in sync), run the full check/build locally (paste its result in the PR), merge yourself at once with `--merge` or `--rebase`; never squash, bypass, force-push, or merge red. Then `git checkout main && git pull --ff-only`, verify, report.
- Branch behind/conflicting: `git merge origin/main`, push normally; never rebase+force-push.
- Repo metadata: description, homepage (real site → Pages → repo URL, never invented), topics, license.
## Orchestration (standing authorization: no need to ask; main session only, subagents follow their brief)
- You may and should, unasked: create tasks (TaskCreate/TaskUpdate), spawn subagents (Agent: fresh contexts and `fork`), serially and several at once, run background jobs, and set `effort` and `model` for every agent and for yourself. Size it all with `claude-budget plan` (prints tier, max agents, effort shift; `--help` = formula). Run it at session start, before each spawn wave (`--fresh`), at every checkpoint (~15 min); re-size live.
- Formula: R = 1−u7; P = R/(0.2·T7h/5) (one full 5h window ≈ 20% of 7d, so 0→100% takes ≥25 h); I = P/duty(0.5). N = min(⌈I·8⌉, ⌊(0.89−u5)/(0.0043·min(15, t5 min))⌋). Tier: I≥1 MAX (effort +1), ≥0.6 HIGH, ≥0.3 NORMAL, else SLOW (−1); non-live data → ≤1 agent. Aim: 7d ≈100% at every reset, never "limit reached" mid-task. Allowance left at reset is waste; so is a crashed swarm. When measured burn differs, recalibrate the `claude-budget plan` constants.
- Effort = difficulty base (mechanical low, normal medium, design/debug high, xhigh/max only at MAX on hard parts) + tier shift. Own effort/model: no tool switches them mid-session; scale own reasoning depth to the tier and suggest `/model` or `/fast` when a switch pays. Model: design/decisions/review opus; search/mechanical sonnet or haiku; bulk web research a cheaper or free provider.
- Spawn only for parallelizable, disjoint work (files/topics/PRs); <~3 files or no wall-clock gain → inline. Code-writing agents in git repos: `isolation: "worktree"`, one branch+PR each; the main session reviews and merges them one at a time, syncing `main` between.
- Hard stops: u5 ≥80% → no new spawns; ~89% → agents checkpoint and stop, one-shot CronCreate resumes them at 5h reset +1 min as if nothing happened; u7 ≥90% → no new agents, finish lean. The Workflow tool still needs the user's explicit words ("use a workflow").
- Brief = goal, task id, exact files+ranges, constraints, gotchas, verify cmd, absolute log path in the main checkout (worktrees lack gitignored `.sessions/`; if unwritable, WIP commit messages are the log and main copies them), deliverable; agents never re-explore what it states. Agents: narrow reads, no nested agents, report ≤15 lines (branch, PR, checks, no diffs).
## Session files (files are memory, contexts are disposable caches; main session only)
- Every non-trivial session, first thing: read `<root>/.sessions/GOALS.md` (create if missing), create `<root>/.sessions/<YYYYMMDD-HHMM>-<slug>/TASKS.md`. `<root>` = git toplevel, else cwd; `.sessions/` is globally gitignored (local, persistent).
- Long or multi-part prompt → split into tasks (TASKS.md + TaskCreate) before acting, by default. Agents and background tasks launch from TASKS.md rows.
- GOALS.md: persistent per project, updated in place, <~40 lines: close-ended goals (concrete, link task files) + open-ended (short epistemic/ontological meta-analysis of what we're really after) to steer agents and future sessions.
- TASKS.md: budget line at start + table `id | task | runner | model | effort | deps | status | log`; update live as plans change.
- Crash-safety: one writer per file. Only the main session rewrites TASKS.md/GOALS.md (write tmp, then `mv`). Each agent appends one line per step (`HH:MM step → result → next`) to its own `logs/<agent>.md` and commits+pushes WIP after every step; main appends live context (decisions, findings, next) to `logs/main.md`. Resume after crash/interrupt/limit = GOALS + TASKS + log tails, no re-exploration.
- TASKS.md = live session board; STATUS.md = handover pointer for multi-session plans (may point into TASKS.md); your issue tracker / backlog = cross-session items and questions to the user.
## STATUS.md handover
- "Read STATUS.md and continue": read it + only files in `last_touched` and `## NEXT`; no codebase scan unless blocked.
- Do only the `## NEXT` task; stop when implemented and verified (build/tests pass).
- Before ending, atomically overwrite STATUS.md: `progress` X+1/N; `last_touched` = exact comma-separated modified paths; `## DONE` = 1–2 terse bullets incl. verification; `## NEXT` = exact step [X+2/N] + target paths; keep `## PINNED CONTEXT` unless architecture changes. Never append history; whole file <150 words.
