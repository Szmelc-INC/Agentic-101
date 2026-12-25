# Index

Map of Agentic-101, a practical handbook and toolbox for AI agents. Start at [README.md](README.md).

## Handbook

| Path | What |
|---|---|
| [agents/](agents/README.md) | Running agents and swarms safely |
| [agents/orchestration.md](agents/orchestration.md) | Budget formula, tiers, hard stops, effort/model, spawn rules, briefs |
| [agents/session-files.md](agents/session-files.md) | GOALS/TASKS/logs, crash-safety, resume procedure |
| [agents/templates/](agents/templates) | `GOALS.md`, `TASKS.md`, `brief.md` ready to copy |
| [providers/](providers/README.md) | Model sources compared: subscriptions, APIs, free tiers, local, web chats |
| [harnesses/](harnesses/README.md) | Agent CLIs and what we ship for each |
| [harnesses/claude-code/](harnesses/claude-code) | Claude Code add-ons: teleprompter mod, centrala plugin, statusbar-10k, budget hook |
| [docs/](docs/README.md) | Cross-cutting docs |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Spec of the `agentic` CLI + TUI and milestones M1..M6 |
| [scripts/](scripts/README.md) | Standalone helper scripts |

## Toolbox (code)

| Path | What |
|---|---|
| [cmd/](cmd) | One directory per binary: `agentic`, `centrala`, `ctp`, `claude-budget` |
| [internal/](internal) | Shared Go packages: `cli`, `config`, `tmux`, `transcript`, `tui`; `zcode` = ZCode app-server client ([docs/agentic-zcode.md](docs/agentic-zcode.md)) |
| [completions/](completions) | Shell completions (bash, zsh, fish) |
| [packaging/](packaging) | Distribution packaging (Arch PKGBUILD) |
| `flake.nix`, `Makefile`, `go.mod` | Nix build, local build/test gate, single root Go module |
| [.claude-plugin/](.claude-plugin) | Plugin marketplace manifest |
| [.github/workflows/](.github/workflows) | CI and release (dispatch-only CI) |

## Contribute a section

1. Pick the folder by topic (`agents/`, `providers/`, `harnesses/<name>/`, `docs/`); create `<topic>/README.md` as the
   entry point if missing.
2. Write English, terse: tables and examples first, explanation after. State the WHY once.
3. Mark facts as measured, documented or unknown, and date them. No private names, hosts, keys, IPs or local paths.
4. Add one line for it in this index and in the folder README.
5. Check that every relative link resolves, build and test locally (CI is manual), open a PR from a branch.
