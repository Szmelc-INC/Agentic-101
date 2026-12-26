# Roadmap: `agentic`, one CLI + TUI to find, run and manage everything

Status: M1–M6 done (v0.3.0). Next: polish (see Known gaps in each docs/agentic-*.md). Go, cobra (CLI), bubbletea + lipgloss (TUI). One root module, binary `cmd/agentic`.

## Goal

One tool answering: what agents and providers do I have, what state are they in, what are they allowed to do, and
how do I switch or restore them. Everything scriptable (CLI, `--json`) and browsable (TUI).

## Command tree

```
agentic
  status [--json]                     one screen: budget, running agents, sessions, health
  budget   now|plan|route|watch|…                  = claude-budget
  centrala [MISSION]|ls|resume|perm|…             = centrala (alias hq)
  config   list|show|edit|diff <harness>
  snapshot create|list|diff|restore <harness> [name]
  session  list|show|resume|export|board [id]     board = .sessions GOALS/TASKS view
  backup   run|list|restore|schedule|prune        scheduled, encrypted-optional, retention
  profile  list|show|new|use|diff|delete <name>   named bundle: config + rules + plugins per harness
  army     status|watch|limits|queue|health       central dashboard over all providers and agents
  autopilot status|tick|rank|mode|max|…          unattended workers over a task queue (docs/agentic-autopilot.md)
  harness  list|detect|install <name>
  provider list|probe|limits <name>
  zcode    run|usage|sessions          headless ZCode app-server driver (docs/agentic-zcode.md)
  tui                                  full-screen UI (default when stdin is a TTY and no args)
  completion bash|zsh|fish
```

Global flags: `--json`, `--no-color`, `--root`, `-v`.

## TUI screens

```
+- agentic ------------------------------------------------------+
| [1] Status  [2] Sessions  [3] Profiles  [4] Backups  [5] ARMY  |
+----------------------------------------------------------------+
| Budget   5h [########--] 78%  reset 16:04   7d [###-------] 31% |
| Tier     HIGH   max agents 3                                    |
| Agents   agent-docs   doing  15:42 ported probe.go             |
|          agent-budget doing  15:40 tests green                  |
| Profile  claude-code: work   (agentic profile use <name>)       |
+----------------------------------------------------------------+
| q quit   tab next   enter open   / filter   r refresh           |
+----------------------------------------------------------------+

Sessions                               Profiles
 id               slug      state       * work     claude-code  rules:4 plugins:3
 20261225-1445    orchestr  doing         lowcost  claude-code  rules:2 plugins:1
 20261224-0900    refactor  done          local    aider        model: ollama
 [enter] board  [r] resume  [e] export   [u] use  [d] diff  [n] new

ARMY
 provider        window      used   resets     state
 claude (sub)    5h / 7d     78/31  16:04      ok
 gemini (free)   day         14/80  00:00 UTC  ok
 groq            day         12/100 00:00 UTC  ok
 local (ollama)  -           -      -          up
 queue: 3 waiting   running: 2   last error: gemini 429 (bucket flash)
```

## Data model

| Entity | Fields | Stored |
|---|---|---|
| Harness | name, detect rule, config paths, plugin dir | built in + `harnesses/*/` |
| Profile | name, harness, config files, rules, plugins, env | `<data>/profiles/<harness>/<name>/` |
| Snapshot | id, harness, time, file manifest (path, hash) | `<data>/snapshots/` |
| Session | id, root, slug, goals, tasks, logs, state | `<root>/.sessions/` (read-only view) |
| Backup | id, time, scope, archive path, retention | `<data>/backups/` + index |
| Provider | name, kind, probe, limits (live/documented) | built in + user config |
| Limit | provider, bucket, used, cap, reset_at, source (measured/documented/unknown) | ledger `<data>/ledger.json` |
| Agent run | id, task id, runner, model, effort, state, last log line | derived from session logs |

`<data>` = XDG data dir. Config in XDG config dir (`agentic.toml`). Profiles switch by symlink or copy with a
snapshot taken first, so `profile use` is always undoable.

## Data sources (pluggable)

```go
type Source interface {
    Name() string
    Probe(ctx context.Context) (Status, error)   // live limits and health
}
```

| Source | Provides | Origin |
|---|---|---|
| claude-budget | 5h/7d usage, resets, tier, max agents | [internal/provider/claude](../internal/provider/claude) over [internal/budget](../internal/budget) |
| session boards | sessions, tasks, agent log tails | `.sessions/` files, [format](../agents/session-files.md) |
| Gemini / Groq / Cohere | headers and 429 bodies | HTTP, keys from env |
| Ollama | `/api/ps`, `/api/tags` | local HTTP |
| Web chats | availability, cooldowns | driver ledger (optional plugin) |
| Harness config dirs | configs, plugins | filesystem |

New provider = one file implementing `Source` plus a registry line; nothing else changes.

## Packaging

- One root Go module, binary in `cmd/agentic`, logic in `internal/` (sources, profiles, snapshot, backup, session, tui).
- Existing `cmd/claude-budget` and `cmd/ctp` stay separate binaries sharing `internal/`.
- `packaging/arch/PKGBUILD`, `flake.nix` (add `agentic`), completions generated by cobra into `completions/`.
- Tests: table tests for parsers and limit math; golden files for CLI `--json`; bubbletea model tests via `teatest`.
- CI is dispatch-only; every change built and tested locally before merge.

## Milestones

| M | Scope | Done when |
|---|---|---|
| M1 | Tracer: `agentic status` (claude-budget + session list), `--json` | prints real data end to end |
| M2 | TUI shell: tabs, Status and Sessions screens | `agentic tui` navigable |
| M3 | Profiles + snapshots + config diff for Claude Code | `profile use` round-trips safely |
| M4 | Backups: run, list, restore, schedule (systemd user timer / cron), prune | restore verified in tests |
| M5 | ARMY dashboard: provider sources, ledger, queue, health | live limits for 3+ providers |
| M6 | More harnesses (Codex, Gemini CLI, opencode, Aider), packaging, completions, docs | `pacman`/`nix` install works |

Order is a DAG: M1 freezes the `Source` and `Status` contracts; M2, M3 and M5 plug into them in parallel; M4 needs
M3 snapshots; M6 needs M3 profiles.

## Contracts (frozen in M1)

New work plugs in here without touching callers.

| Contract | Where | Rule |
|---|---|---|
| `provider.Source{Name; Probe(ctx) (Status, error)}`, `Status`, `Window`, `Kind*`, `State*`, `Origin*` | [internal/provider](../internal/provider/provider.go) | new provider = new package + `provider.Register` in `init()` + one blank import in [internal/provider/all](../internal/provider/all/all.go) |
| `state.Report` / `state.Gather(ctx, Options)` | [internal/agentic/state](../internal/agentic/state/state.go) | CLI and TUI render a Report; they never read sources directly |
| `session.Session`, `Task`, `Parse`, `List`, `Load`, `Root` | [internal/session](../internal/session/session.go) | read-only view of `.sessions/` |
| `cli.Register(order, func(*Env) *cobra.Command)`, `cli.Env`, `cli.DefaultCmd` | [internal/agentic/cli](../internal/agentic/cli/root.go) | one file per command group, self-registering; the TUI sets `DefaultCmd` |
| `autopilot.TaskSource`, `Budget`, `Units`, `Notifier` | [internal/autopilot](../internal/autopilot/contracts.go) | new task source or process manager = one implementation; the engine never calls programs itself |
| Styles, gauges, tables, colored help | [internal/budget/ui](../internal/budget/ui) | reuse; palette from `config.Default().Colors` |

Register orders: status 10, budget 15, config 20, snapshot 30, session 40, backup 50, profile 60, army 70, autopilot 75, centrala 77, harness 80,
provider 90, zcode 95, tui 100.

## NEXT

All milestones landed: M1 status (#14), M2 TUI (#16, #18), M3 profiles + snapshots (#19), M4 backups (#21),
M5 ARMY (#17), M6 harnesses + install (#20) and packaging (v0.3.0). Docs per area: [tui](agentic-tui.md),
[profiles](agentic-profiles.md), [backup](agentic-backup.md), [army](agentic-army.md),
[harnesses](agentic-harnesses.md).

### M1 (done)

First slice (tracer bullet), no polish:

1. `cmd/agentic/main.go` with cobra root + `status` subcommand, `--json`.
2. Reuse `internal/budget/source` (the `Source` interface, `probe` and `snapshots`) for the Claude source (import the
   package; no shelling out).
3. `internal/session`: list `.sessions/*/TASKS.md` under the git root, parse the budget line and task table
   (see [session-files.md](../agents/session-files.md)).
4. `agentic status` prints budget line + sessions with task counts per status.
5. Smoke test: run it in this repo; add a table test for the TASKS.md parser.

Defer: TUI, profiles, backups, other providers, completions.
