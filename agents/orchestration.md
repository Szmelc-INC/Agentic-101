# Orchestration: spawning agents without wasting or crashing the allowance

Rules for an agent session that may create tasks and spawn sub-agents on its own. Put the short form in your
harness instructions (for Claude Code: `CLAUDE.md`) and let a sizing tool print the numbers.

## Why

| Fact | Consequence |
|---|---|
| Subscription allowance is use-it-or-lose-it: a 7-day window resets whether or not you used it | Unspent % at reset is pure waste. Optimize useful work per allowance, not caution |
| A 5-hour window caps burst speed | One full 5h window is about 20% of the 7d window, so 0 to 100% takes at least ~25 h |
| A swarm that hits the limit mid-task loses the work in flight plus the prompt cache | A crash is double waste. Stop early and resume, never hit the wall |

Target: 7d usage near 100% at every reset, zero "limit reached" mid-task.

## Standing authorization

If the user grants it once (in the harness instructions), the main session may, without asking each time:
create tasks, spawn sub-agents (fresh context or fork), run background jobs, and set `effort` and `model` for each.
Sub-agents follow their brief and never spawn further agents. Destructive or irreversible acts still need a human.

## Budget formula

Inputs: `u5`, `u7` = used fraction of the 5h and 7d windows; `T7h` = hours until 7d reset; `t5` = minutes until 5h reset.

```
R   = 1 - u7                          remaining weekly allowance
P   = R / (0.2 * T7h / 5)             pace: fraction of "full speed" needed to land at 100%
I   = P / duty                        intensity; duty = 0.5 (share of time agents actually burn)
N   = min( ceil(I * 8),               max parallel agents
           floor((0.89 - u5) / (0.0043 * min(15, t5))) )   5h headroom / burn of one agent per minute
```

| Tier | Intensity | Effort shift |
|---|---|---|
| MAX | I >= 1 | +1 |
| HIGH | I >= 0.6 | 0 (lean up on hard parts) |
| NORMAL | I >= 0.3 | 0 |
| SLOW | below | -1 |

If usage data is not live (cached, stale), cap at 1 agent. The constants (0.0043 per agent-minute, duty 0.5) are
defaults: recalibrate them when measured burn differs.

### Worked example

Live probe: `u5 = 48%`, `u7 = 19%`, 7d reset in `T7h = 37 h`, 5h reset in `t5 = 40 min`.

```
R = 0.81
P = 0.81 / (0.2 * 37 / 5) = 0.81 / 1.48 = 0.55
I = 0.55 / 0.5            = 1.1          -> tier MAX (effort +1)
N = min( ceil(1.1*8) = 9,  floor((0.89-0.48) / (0.0043*15)) = floor(0.41/0.0645) = 6 ) = 6
```

Six agents fit by the 5h window. In practice also cap by how many disjoint pieces of work exist: the work in the
example had 2, so 2 agents ran. The formula is a ceiling, not a target.

## Hard stops

| Condition | Action |
|---|---|
| `u5 >= 80%` | No new spawns |
| `u5 ~ 89%` | Agents checkpoint (log + WIP commit) and stop. Schedule a one-shot cron/timer at 5h reset +1 min that resumes them from files |
| `u7 >= 90%` | No new agents; finish lean in the main session |

Resume must look like nothing happened: the agent reads GOALS, TASKS and its own log tail
(see [session-files.md](session-files.md)).

## Effort and model

| Work | Effort base | Model |
|---|---|---|
| Mechanical (rename, port, format) | low | small/fast |
| Normal implementation, docs | medium | mid |
| Design, debugging, review | high | strongest |
| Hard parts only, at tier MAX | xhigh / max | strongest |

Final effort = base + tier shift. The main session cannot switch its own model mid-run: scale reasoning depth to the
tier and suggest a manual model/fast-mode switch when it would pay. Bulk web research can go to free web chats
(see [providers](../providers/README.md)).

## Spawn or inline

| Spawn | Inline |
|---|---|
| Parallelizable and disjoint (files, topics, PRs) | Fewer than ~3 files |
| Wall-clock gain is real | No wall-clock gain |
| Each piece has a clear verify command | Needs your context to decide |

Code-writing agents in git repos: one worktree, one branch, one PR each. The main session reviews and merges them
one at a time, syncing `main` between merges.

## Brief contents

Agents never re-explore what the brief states. See [templates/brief.md](templates/brief.md).

Goal; task id; exact files and line ranges; constraints (what NOT to touch); gotchas; verify command; absolute log
path in the main checkout (worktrees lack gitignored session dirs; if unwritable, WIP commit messages are the log);
deliverable (report of at most ~15 lines: branch, PR, checks, no diffs).

## Implementation

[`claude-budget plan`](../docs/claude-budget.md) (in [cmd/claude-budget](../cmd/claude-budget); pending) reads the
live probe and prints tier, max agents and effort shift using this formula. Any equivalent script works; the
contract is the formula above.
