# autopilot: unattended workers, sized by the budget

`agentic autopilot` (alias `ap`) keeps a small pool of headless agent sessions busy with a task queue. A systemd
timer runs one **tick** per minute. A tick reads the [budget plan](claude-budget.md), enforces the limits, and starts
workers for the best tasks. It aims to spend the whole weekly allowance without ever running into the 5h limit in
the middle of a task.

Nothing starts by itself: the timer ships disabled.

## Requirements

| Contract | Built-in implementation | Needs |
|---|---|---|
| `TaskSource` | a `sz`-compatible task CLI | `sz ls --all --json`, `sz set ID key=value… -m MSG`, `sz show ID` |
| `Budget` | `claude-budget plan --json` | [claude-budget](claude-budget.md) (this repo) |
| `Units` | `systemd-run --user`, one transient unit `ap-<id>` per worker | systemd |
| launcher | `centrala -s SLUG -m MODEL -e EFFORT PROMPT -- -p` | [centrala](centrala.md) (this repo) |
| `Notifier` | `dc-notify -s LEVEL -t TITLE -F "k\|v"` | optional, `"notify": ""` turns it off; failures are logged |

The interfaces are in [contracts.go](../internal/autopilot/contracts.go). A new task source or process manager
implements one of them; the engine stays the same.

## Set up

```sh
agentic autopilot config --init          # <config>/agentic/autopilot.json, every field has a default
agentic autopilot prompt worker          # read what a worker is told; copy it to adapt (see Prompts)
agentic autopilot tick --dry-run         # every decision, nothing done
systemctl --user enable --now agentic-autopilot.timer
```

Workers need two Claude Code hooks, or the hold limit has no effect and only the kill limit protects the window:

```json
{ "hooks": {
  "PreToolUse": [{ "matcher": "*", "hooks": [{ "type": "command", "timeout": 10,
    "command": "[ -z \"$SZ_AUTOPILOT\" ] || exec agentic autopilot hook pre" }] }],
  "Stop": [{ "hooks": [{ "type": "command", "timeout": 10,
    "command": "[ -z \"$SZ_AUTOPILOT\" ] || agentic autopilot hook stop; true" }] }] } }
```

Outside a worker (`$SZ_AUTOPILOT` unset) they do nothing. The hold hook keeps a cooperative worker inside the budget.
It is not a sandbox: what a worker may do is decided by the permission settings of the session it runs in.

## What a tick does

1. Another tick running, `stopped` set, or no budget plan → nothing. `until` reached → turns the timer off.
2. Blocked tasks whose questions (`Q-…` deps) are all answered go back to `todo`.
3. **Guard**, by used share of the windows (defaults):

   | | 5h | 7d | Effect |
   |---|---|---|---|
   | spawn stop | 88% | | no new regular workers; running ones finish (drain) |
   | hold | 97% | 98.5% | workers may only checkpoint (`git`, `sz`, …) and exit; resumes after the 5h reset |
   | kill | 99% | 99.3% | every worker is stopped |

4. **Ranker first**: once per 5h window one `ranker` worker scores the queue; the others wait for it, 30 min at most.
5. **Queue**: tasks tagged `autopilot` in `todo`/`inbox`, or `doing` and claimed by the autopilot (= resume), with all
   deps done. Order: resumed → top tags → score `U·V·I / (C·R)` → priority. `U` is 1 + the open tasks depending on it
   (max 5); value, interface stability, cost and rework risk (1–5) come from the ranker, else from the priority.
6. Free slots = min(plan, `max`) − running. Each gets the next task. A task that ran 4 times without finishing is
   blocked for a human. With an empty queue a `curator` worker looks for new work, every 10 min at most.
7. **Trickle**: past the spawn stop, once every regular worker is gone, one worker at a time does one small item until
   99.5%. `autopilot trickle off` skips this until the next reset.
8. **Pace regulator** (every `limits.regulate_every_s`, 30 min; 0 = off): measures the 5h burn rate since its last
   sample, projects u5 at the 5h reset (`proj = u5 + rate·t5`) and compares it with the landing target
   `min(land5, u5 + (1 − u7) / ratio / t7 · min(t5, t7))`: as much of the 5h window as the rest of the 7d window needs,
   at most `land5` (95%). Outside `band5` (±5 pp) it moves one step on the ladder `0×NORMAL → 1×NORMAL → 1×HIGH →
   2×HIGH → 3×HIGH → 4×HIGH` (writes `max` and `mode`), two steps down when the projection crosses the 5h hold with
   over an hour left. It never stops a running worker, does not climb while fewer workers run than allowed (starved
   queue or budget), restarts at `1×NORMAL` in every new 5h window and freezes after two direction reversals in one
   window. A budget reading that is not live keeps the level. A manual `max`/`mode` lasts until its next run.
9. **Daily review** (every `limits.review_every_s`, 24 h; 0 = off): one `review` worker, in its own slot, audits the
   last day (tasks, autopilot log, PRs, session logs), re-checks claimed outcomes, reopens or fixes what is missing,
   updates the 7-day goals and adds the next tasks to the queue.

Two workers in a row that fail within 5 minutes stop the autopilot and send a notification. `start` resumes it.

## Commands

| Command | What it does |
|---|---|
| `autopilot`, `autopilot status [--json]` | plan, limits, workers, queue, log tail |
| `tick [--dry-run]` | one pass |
| `stop`, `start`, `kick` | pause spawning, resume, run a tick now |
| `mode [AUTO\|ECO\|NORMAL\|HIGH\|MAX]` | base model and effort; `AUTO` follows the budget tier |
| `max [N]`, `until [DATE\|EPOCH\|clear]`, `trickle [on\|off]` | worker cap, auto-off time, trickle phase |
| `regulate [--dry-run]` | run the pace regulator now; prints `L→L (cap×MODE) rate proj target: why` |
| `kill ID` | stop one worker; the task stays in the queue |
| `rank`, `rank show [--all]` | run the ranker now, print the scored queue |
| `score ID V I C R [why]` | used by the ranker |
| `escalate ID EFFORT [why]` | used by a worker: the next run of this task uses another effort |
| `wait ID UNIT` | used by a worker: park the task until a long job (a systemd unit) has ended |
| `agentic tui --tab autopilot` | the same data live, with keys for the switches |
| `config [--init]`, `prompt NAME` | effective config, prompt templates |
| `hook pre\|EVENT` | Claude Code hooks; `hook pre` exits with 2 to refuse a tool call |

## Config and prompts

`<config>` is `$XDG_CONFIG_HOME` or `~/.config`. `autopilot config` prints every field. Environment variables win over
the file: `AP_MAX`, `AP_MODE`, `AP_MODEL[_NORMAL|_ECO]`, `AP_HOLD5`, `AP_KILL5`, `AP_HOLD7`, `AP_KILL7`, `AP_ECO5`,
`AP_THOLD5`, `AP_TKILL5` and `BP_RATIO`, `BP_SPAWN5`, `BP_PAUSE5`, `BP_B5`. A config that does not parse or has
inconsistent limits stops the tick with an error.

`limits.ratio` with `limits.ratio_until` sets `BP_RATIO` until a date, e.g. during a promotion that changes how much of
the 7d window one 5h window costs.

Prompts are Go templates. `<config>/agentic/autopilot/prompts/{worker,trickle,curator,ranker,review}.md` replace the built-in
ones; keep your own rules, names and paths there. Fields: `.ID .Mode .Model .Effort .Self .Tag .U5 .Queue`. A template
that does not render stops the spawn; it never falls back to the built-in text. Keep the list of forbidden acts when
you write your own.

## State

`$XDG_STATE_HOME/agentic/autopilot` (`state_dir`), one small text file per fact, described in
[state.go](../internal/autopilot/state.go). `autopilot.log` has every decision.

## Tests

`go test ./internal/autopilot` runs every tick path against stand-ins for all external commands. The engine replaces a
bash prototype with the same state files; to compare both on the same scenarios (commands with full prompts, state and
log must match):

```sh
AUTOPILOT_LEGACY=/path/to/prototype AUTOPILOT_LEGACY_CONFIG=~/.config/agentic/autopilot.json \
  go test -run LegacyParity ./internal/autopilot
```

## Known gaps

- Only Claude Code workers (through `centrala`) and only systemd. Other harnesses need a launcher contract.
- The budget is one Claude subscription; limits of other providers ([army](agentic-army.md)) are not used yet.
