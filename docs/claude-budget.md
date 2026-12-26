# claude-budget

Tracks the Claude Code usage limits (the **5-hour** and **7-day** windows),
warns before the weekly allowance runs out, and tells agent orchestrators how
many agents at which effort to run right now.

```
claude-budget now           # 5h/7d %, reset countdowns, burn rates, projection, pace
claude-budget plan          # MAX|HIGH|NORMAL|SLOW|LEAN|PAUSE, agent cap, effort shift
claude-budget route [JOB]   # who does a job now: Claude, a szr route, WRAPI, or wait
claude-budget history -d 3  # aligned table + 7d sparkline (snapshots)
claude-budget watch         # one alert check (systemd timer)
claude-budget eco-hint      # one line for scripts/skills: LEAN | OK | UNKNOWN
claude-budget tui           # live dashboard
```

Every command takes `--json` where it prints data, `--no-color` (or
`NO_COLOR`), `--config FILE` and `--source auto|free|oauth|probe|snapshots`.
`claude-budget completion zsh|bash|fish` prints completions (installed by the
packages).

## Data sources

| `--source` | what | cost | accuracy |
|---|---|---|---|
| `oauth` | `GET https://api.anthropic.com/api/oauth/usage` (header `anthropic-beta: oauth-2025-04-20`) with the Claude Code OAuth access token from `$CLAUDE_CONFIG_DIR/.credentials.json` or `~/.claude/.credentials.json` (`oauth_credentials` overrides) | free (no tokens), cached `oauth_cache_s` (60 s) in `~/.cache/claude-budget/oauth.json` | live, exact (`utilization_precise`) |
| `probe` | one tiny live request: `claude -p ok --model haiku --output-format stream-json --verbose --tools "" --setting-sources "" --no-session-persistence`, run in `~/.cache`; the `rate_limit_event` line carries both windows | one haiku call, cached `probe_cache_s` (300 s) in `~/.cache/claude-budget/probe.json` | live |
| `snapshots` | samples the statusline hook ([`harnesses/claude-code/budget-hook`](../harnesses/claude-code/budget-hook)) records | free | lags; only moves while a Claude Code UI is open, undercounts other sessions and claude.ai |
| `auto` (default) | oauth, then probe, then snapshots | | |
| `free` | oauth, then snapshots; never spends tokens (the systemd timer uses it) | free | |

`--fresh` skips the oauth and probe caches. The cache is written atomically (temp file +
rename) and has the same shape as the older `budget-plan` prototype's cache.

`now`, `eco-hint`, `watch` and `tui` use the snapshot history for burn rates
and the live reading for the current values (rates from snapshots are kept
only when they describe the same 7-day window). `history` always reads
snapshots. The output says where the numbers came from (`source oauth`,
`probe (cached 2m ago)`, `snapshots`, `snapshots (live sources failed)`).

The oauth source only reads the access token and sends it only to the usage
endpoint. It never prints, logs or caches the token (the cache holds the
percentages), never writes the credentials file and never uses the refresh
token: refreshing would rotate it under Claude Code. An expired token is an
error, so `auto` falls through to the probe until Claude Code refreshes it.
Use `--source probe` (or `"source": "probe"`) to never touch the credentials.

## plan

Sizes agents and effort so the 7d allowance lands at about 100% by its reset
without hitting the 5h limit mid-task. All values are fractions 0..1.

```
R  = 1 - u7                          unspent weekly allowance
P  = R / (ratio * T7 / 5)            7d pressure (T7 = hours to the 7d reset);
                                     ratio = share of 7d one full 5h window costs
I  = P / duty                        intensity; duty = share of remaining hours
                                     with sessions actually running
N7 = clamp(ceil(I * nmax), 1, nmax)
N5 = floor((pause5 - u5) / (b5 * max(1, min(check, t5))))
                                     t5 = minutes to the 5h reset; b5 = 5h burn
                                     per agent per minute
agents = min(N7, N5)
```

Tiers by `I`: `>= 1` MAX (effort +1), `>= 0.6` HIGH, `>= 0.3` NORMAL, else
SLOW (effort -1). Then, in this order:

1. non-live data (snapshots, or the probe failed): at most 1 agent, MAX/HIGH
   become NORMAL, and `src` says `FALLBACK`;
2. `u7 >= stop7` (0.90): LEAN, 0 agents;
3. `u5 >= spawn5` (0.80): 0 new agents;
4. `u5 >= pause5` (0.89): PAUSE (wins over LEAN).

Effort shift: MAX +1, HIGH/NORMAL 0, SLOW/LEAN/PAUSE -1.

Output, text and `--json`:

```
MAX agents<=5 effort+1 · I=1.09 P=0.54 · 5h 51% (reset 59m, resume 13:00) · 7d 19% (reset 37.2h) · live
{"tier":"MAX","agents":5,"effort_shift":1,"P":0.54,"I":1.09,"u5":0.51,"u7":0.19,"h_to_7d_reset":37.2,"min_to_5h_reset":59,"resume_at":"13:00","src":"live"}
```

`resume_at` is one minute after the 5h reset, local time.

Constants, highest priority first: flag (`--ratio --duty --nmax --b5 --check
--spawn5 --pause5 --stop7`) > env (`BP_RATIO BP_DUTY BP_NMAX BP_B5 BP_CHECK
BP_SPAWN5 BP_PAUSE5 BP_STOP7`; `BP_CACHE_S` for the probe cache) > config key
`plan` > default.

| constant | default | meaning |
|---|---|---|
| `ratio` | 0.20 | share of 7d one full 5h window costs (full throttle burns 100% in 25 h) |
| `duty` | 0.5 | share of the remaining hours with sessions running |
| `nmax` | 8 | agent ceiling |
| `b5` | 0.0043 | 5h burn per agent per minute (3 agents measured at about 1.3%/min) |
| `check_min` | 15 | minutes between agent checkpoints |
| `spawn5` / `pause5` / `stop7` | 0.80 / 0.89 / 0.90 | cutoffs above |

## route

`route` turns the budget into a hand-off decision. It answers one question
per kind of job: who does it right now? The answer is Claude itself, a
[szmelc-router](https://github.com/Szmelc-INC/szmelc-router) route (run through
the `szr` wrapper, which loads the keys), WRAPI, or nobody until the 5h reset.
The policy is §3 of `ROUTING.md` (`compute/ROUTING.md` in `~/.important`).
`route` reads the budget once. The tier and agent cap are the same as `plan`
(same `BP_*` env and config `plan`). The eco verdict is the same as `eco-hint`.

| level | when | Claude keeps |
|---|---|---|
| `full` | plan MAX or HIGH, eco-hint OK | design, code, review, small mechanical parts |
| `normal` | plan NORMAL, eco-hint OK (or UNKNOWN) | design, decisions, code that matters |
| `lean` | plan SLOW, or eco-hint LEAN | only decisions and final review |
| `finish` | plan LEAN (u7 ≥ `stop7`) | finishes lean, no new agents |
| `pause` | plan PAUSE (u5 ≥ `pause5`) | nothing: checkpoint, resume after the reset |

| job (aliases) | full | normal | lean / finish | pause |
|---|---|---|---|---|
| `private` (secret) | `private` | `private` | `private` | `private` |
| `bulk` (summarise, extract, classify, rewrite) | claude, over 50 items `bulk` | `bulk` | `bulk` | `bulk` |
| `long` (dump, context) | `long` | `long` | `long` | wait |
| `reason` (second-opinion) | claude | `reason` | `reason` | wait |
| `quick` (label, small) | claude, over 50 items `quick` | `quick` | `quick` | wait |
| `web` (search, research) | wrapi | wrapi | wrapi | wait |
| `code` (draft, docs) | claude | claude | `reason` drafts, Claude reviews | wait |
| `decide` (design, review) | claude | claude | claude | wait |

Private data never reaches Claude or WRAPI: `private` is a local-only chain.
`--items N` sizes bulk and quick jobs. Above 1,000 items the hint says to pack
many items into one call, or to use `army plan`.

```
$ claude-budget route summarise --items 300
bulk · szr exec -m bulk -q -f FILE "…" · full: over ~50 items, bulk work goes to the router
$ claude-budget route review
claude · full: design, decisions and final review stay with Claude
$ claude-budget route long --json | jq -r .cmd
szr exec -m long -q --timeout 60 --deadline 10m -f FILE "…"
```

The first word of a one-job line is the target: a szr route (`private`, `bulk`,
`long`, `reason`, `quick`), `claude`, `wrapi` or `wait`. A script can read it
with `cut -d' ' -f1`. With no JOB, `route` prints a header line (level, plan tier,
eco verdict, source) and then one row per job. `--json` prints one object:
`level tier agents eco eco_reason keeps src` and `resume_at` (at pause), then
`job runner route cmd why` for one job or `routes` for all of them. When there is no
budget data at all (no snapshots, no live source), `route` still answers and
assumes `normal`.

## The numbers (`now`)

- **pace line**: where an even burn would be now: `elapsed / 168h × 100`.
- **you can spend**: `(100 − used) / days_left` %/day, landing on 100% at reset.
- **burn rate**: average 7d %/h over the trailing 1h/6h/24h, only from
  snapshots of the current window, and only when at least half the span is
  covered.
- **projection**: `used + rate × hours_left`, with the 24h rate when it
  exists, else the week average (`used / elapsed`).
- **LEAN** when 7d is above the pace line by more than `lean_margin`, the
  projection passes 100% before reset, or 5h is at `h5_lean`% or more.
- When the 7d reset is already past, the window has rolled over: current % is
  unknown (shown as a fresh week) and nothing is projected.

## Alerts (`watch`)

Run every 15 min by `claude-budget-watch.timer`. Sends an alert when:

| alert | severity | ping |
|---|---|---|
| 7d crosses 50 / 75 % | `warn` | no |
| 7d crosses 90 % | `fail` | yes |
| projection runs out before reset | `fail` | yes |
| 7d window reset (good news) | `ok` | no |

Delivery: a Discord webhook when `webhook_url` (or env
`CLAUDE_BUDGET_WEBHOOK`) is set, mentioning `ping_user_id` (or env
`CLAUDE_BUDGET_PING_USER`) on pinging alerts. Otherwise `notify_cmd` (default
`dc-notify` on `PATH`) runs without a shell as
`notify_cmd -t TITLE -d DESC -s ok|warn|fail [-F "name|value"]... [-p]`.
Keep the webhook URL in the config file or the environment, never in scripts.

Every alert fires once per 7d window (state in
`~/.local/share/claude-budget/watch-state.json`, written atomically). A jump
past several thresholds sends only the highest one. A failed send is retried
next run. The first run ever adopts the current window without a reset alert.
`claude-budget watch --dry-run` shows what would fire and changes nothing.
With `--source auto` each run makes at most one probe request. At the default 15 min
interval that is about 96 haiku requests a day, counted against the same
limits; set `"source": "snapshots"` in the config if you do not want that.

## Files

| what | path |
|---|---|
| config | `$XDG_CONFIG_HOME/claude-budget/config.json` (`~/.config/...`) |
| snapshots | `$XDG_DATA_HOME/claude-budget/snapshots.jsonl` (`~/.local/share/...`) |
| watch state | `$XDG_DATA_HOME/claude-budget/watch-state.json` |
| probe cache | `$XDG_CACHE_HOME/claude-budget/probe.json` (`~/.cache/...`) |

Upgrading from szmelc-budget: while a new file does not exist, the old one is
read instead (`~/.config/szmelc-budget/config.json`,
`~/.local/state/szmelc-budget/{snapshots.jsonl,watch-state.json}`). Writes go
to the new paths. Once the new hook writes the new `snapshots.jsonl`, the old file
is no longer read: move it across (`mv`, or append it) when you switch, or the
history and the 24h burn rate start from zero.

## Config

Every key is optional; `claude-budget config` prints the effective values.
Keys: `source`, `snapshots`, `state_file`, `probe_cache`, `probe_cache_s`,
`claude_cmd`, `notify_cmd`, `webhook_url`, `ping_user_id`, `thresholds`,
`ping_from`, `lean_margin`, `h5_lean`, `stale_after`, `tui_refresh`, `plan`
(`ratio`, `duty`, `nmax`, `b5`, `check_min`, `spawn5`, `pause5`, `stop7`),
`colors` (`accent`, `accent_text`, `danger`, `danger_text`, `silver`,
`highlight`, `bg`, `panel`, `raised`, `line`, `dim`).

`claude-budget prune --keep-days N` trims old snapshots (watch does it past
8 MiB).

## TUI

`claude-budget tui`: dashboard (gauges with pace marker, rates, projection,
verdict, 24h sparkline) and history view. `tab` switches view, `r` reloads,
`+`/`-` change the history range, `:` opens the command palette (`refresh`,
`dash`, `history`, `days N`, `help`, `quit`; `tab` completes), `F1`/`?` shows
help, `q` quits. With the probe source it refreshes the live reading at most
once per `probe_cache_s`.

## Install

```sh
make test build              # vet + gofmt + tests, bin/ctp and bin/claude-budget
make install PREFIX=$HOME/.local UNITDIR=$HOME/.config/systemd/user
                             # binaries, completions, hook module, user units
systemctl --user enable --now claude-budget-watch.timer
```

Arch: `packaging/arch/PKGBUILD` (package `agentic-101`). Nix:
`nix run .#claude-budget`. After changing `go.mod`/`go.sum`, recompute the
shared `vendorHash` in `flake.nix` (`nix build` prints the expected value, or
hash `go mod vendor` output as a NAR without nix).
