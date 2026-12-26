# Agentic-101

[![CI](https://github.com/Szmelc-INC/Agentic-101/actions/workflows/ci.yml/badge.svg)](https://github.com/Szmelc-INC/Agentic-101/actions/workflows/ci.yml)
![license](https://img.shields.io/badge/license-MIT-105c5c)
![go](https://img.shields.io/badge/Go-1.24+-1f8a8a)
![python](https://img.shields.io/badge/Python-3.9+-c0c0c0)
![claude code](https://img.shields.io/badge/Claude%20Code-add--ons-1f8a8a)

Agentic 101: a public, practical handbook and toolbox for working with AI agents. It covers agent
patterns, providers, harnesses, and the tools and scripts that tie them together. Everything here is
tested on a real daily setup.

| Section | What's inside |
| --- | --- |
| [`agents/`](agents) | Orchestration patterns: tasks, subagents, budgets, crash-safe session files, a `CLAUDE.md` template |
| [`providers/`](providers) | Model providers (cloud, free tiers, local): limits, costs, quirks |
| [`harnesses/`](harnesses) | Agent CLIs and their add-ons, starting with [`claude-code/`](harnesses/claude-code) |
| [`cmd/`](cmd), [`internal/`](internal) | Go programs (one module): `agentic`, `centrala`, `ctp`, `claude-budget` |
| [`scripts/`](scripts) | Small standalone helpers |
| [`docs/`](docs) | Roadmap and design notes |

Full map: [INDEX.md](INDEX.md).

### Tools

| | What | Where |
| --- | --- | --- |
| **agentic** | One CLI + TUI over agents, providers, sessions and limits: `status`, `tui`, `army` (Claude, Ollama, Groq, Gemini, OpenRouter, Z.ai GLM), `profile`/`snapshot`/`config` per harness (Claude Code, Codex, Gemini CLI, opencode, Aider), `backup`, `autopilot` (unattended workers sized by the budget), `budget` and `centrala` (the two tools below as subcommands), `zcode` (headless ZCode/GLM driver); [docs](docs/README.md) | [`cmd/agentic`](cmd/agentic), [`internal/agentic`](internal/agentic) |
| **ctp** | Teleprompter on top: Claude's step-by-step narration in a pinned tmux strip above the session | [`cmd/ctp`](cmd/ctp), [`internal/`](internal) |
| **teleprompter** | The same idea as a Claude Code mod, drawn inside the CLI above the prompt | [`harnesses/claude-code/plugins/teleprompter`](harnesses/claude-code/plugins/teleprompter) |
| **centrala** (`hq`) | Central Claude Code sessions: any mission from anywhere, one workspace each, sticky `cd`, alias-free shell, and `centrala perm` for the agent to tune its own session (live, logged, undoable, guardrailed); plugin with mission context + `/centrala:perm` | [`cmd/centrala`](cmd/centrala), [`docs/centrala.md`](docs/centrala.md) |
| **claude-budget** | 5h / 7d usage budget: free usage endpoint or live probe, burn projection, alerts, a `plan` that sizes agents and effort, and `route`: who does a job now (Claude, a `szr` route, WRAPI) | [`cmd/claude-budget`](cmd/claude-budget), [`docs/claude-budget.md`](docs/claude-budget.md) |
| **statusbar-10k** | Status line with 5h / 7d limits, reset times and live countdowns | [`harnesses/claude-code/statusbar`](harnesses/claude-code/statusbar) |

> Formerly **Szajs-4-Claude**. Old links redirect.

## ctp — teleprompter on top

While Claude works it writes a short line before each step ("Reading the config…", "Now I patch the parser…"). It scrolls away fast. `ctp` pins it in a small strip above Claude, one entry at a time, so you can read it at your own pace and step back through the timeline.

```
 LIVE  7/23 14:02:11 → Edit · Bash                                         ? help
▍Now I patch the parser so empty lines are skipped, then rerun the failing test.
▍
▍
─────────────────────────────────────────────────────────────────────────────────
 Claude Code …
❯ _
```

```sh
ctp split                        # tmux: strip on top, claude below
ctp split -- --model opus -c     # anything after -- goes to claude
```

Works in any terminal (kitty, foot, alacritty, …). Outside tmux, `ctp split` starts a private, invisible tmux of its own (socket `ctp`, no status bar, no Esc delay, true color, mouse): what you see is your terminal split in two, the strip on top and Claude with its usual prompt and status line below. Your own tmux and its config are never touched. Inside tmux it splits the current window. When Claude exits, the strip and the private tmux close with it.

If the [teleprompter mod](harnesses/claude-code/plugins/teleprompter) is installed, Claude started by `ctp split` gets `CTP_STRIP=1` and the mod hides its own band above the prompt, so the narration is shown once, on top.

> The strip follows sessions started through `ctp split` (or any session with `ctp watch -s ID` in another pane or window). A Claude session that is already running cannot be moved under a strip after the fact.

**LIVE / HOLD.** LIVE follows the newest entry. Step back and the strip switches to HOLD: new entries no longer move it, and `+N newer` shows how far behind you are. Stepping forward onto the newest entry switches back to LIVE.

### Keys

From the Claude pane (global tmux keys installed by `split`; in windows without a strip they pass through unchanged):

| Key | Action |
| --- | --- |
| `Ctrl+↑` / `Ctrl+↓` | older / newer entry |
| `Alt+g` | back to LIVE |
| `Alt+z` | collapse the strip to one line / restore |

In the strip itself (click it or switch panes):

| Key | Action |
| --- | --- |
| `k` `↑` wheel / `j` `↓` wheel | older / newer |
| `g` `End` · `0` `Home` | LIVE · oldest |
| `PgUp` `PgDn` `Space` `b` | scroll a long entry |
| `e` | expand to half the window, again to shrink |
| `z` | collapse / restore |
| `t` `Tab` | timeline list (`/` filters, Enter jumps) |
| `:` | command palette: `live` `first` `goto N` `export [file]` `subagents` `final` `rows N` `session ID` `reload` `quit` |
| `?` | help (rendered markdown) |
| `q` | quit |

`ctp unbind` removes the global tmux keys.

### Commands

```
ctp split  [-- claude args]   strip on top, Claude below (tmux)
ctp watch  [-w] [-s ID]       strip in this terminal (second terminal, other multiplexer)
ctp list                      sessions of this directory          (--json)
ctp dump   [-s ID] [--md]     print a session's narration          (--json)
ctp config init|path|show     config file
ctp unbind                    remove the global tmux keys
ctp completion zsh|bash|fish  shell completion
```

Global flags: `--config FILE`, `--no-color` (or `NO_COLOR`), `--json`.

The [teleprompter mod](harnesses/claude-code/plugins/teleprompter) needs no tmux and no alias: it runs inside a plain `claude`, takes the narration straight from the conversation as it is written, and keeps each session's own, pinned above the prompt. `ctp` reads Claude Code's own session transcripts (`~/.claude/projects/<dir>/<session>.jsonl`, or under `$CLAUDE_CONFIG_DIR`), so it needs no plugin and works with any Claude Code session, resumed ones included. Subagent narration and final answers are switchable.

### Config

`ctp config init` writes `~/.config/ctp/config.json` (or `$CTP_CONFIG`):

```json
{
  "rows": 3,
  "subagents": false,
  "final": true,
  "markdown": true,
  "poll_ms": 250,
  "claude": "claude",
  "tmux_keys": { "prev": "C-Up", "next": "C-Down", "live": "M-g", "toggle": "M-z" },
  "tmux_extra": [],
  "colors": { "accent": "#1f8a8a", "live": "#7fffd4", "muted": "#c0c0c0", "danger": "#b83a3a", "dim": "#6c6c6c", "line": "#262626" }
}
```

An empty `tmux_keys` entry disables that key. `tmux_extra` holds extra tmux commands for the private tmux, applied last (e.g. `"set -g mouse off"`). `colors.line` is the border between the strip and Claude.

Tip: `alias cc='ctp split --'` and start Claude with `cc` (`cc --resume`, `cc --model opus`, …).

## Install

**Arch Linux**

```sh
git clone https://github.com/Szmelc-INC/Agentic-101 && cd Agentic-101/packaging/arch
makepkg -si
```

It installs `ctp` with its zsh/bash/fish completions, `statusbar-10k`, and the teleprompter mod under `/usr/share/agentic-101/`.

**Nix**

```sh
nix run github:Szmelc-INC/Agentic-101 -- split
nix profile install github:Szmelc-INC/Agentic-101
```

**Go**

```sh
go install github.com/Szmelc-INC/Agentic-101/cmd/ctp@latest
```

**Claude Code mod** (the in-CLI strip), at the Claude Code prompt:

```
/plugin install teleprompter --marketplace Szmelc-INC/Agentic-101
```

**Status line:** see [harnesses/claude-code/statusbar/README.md](harnesses/claude-code/statusbar/README.md).

## Develop

```sh
make test       # go vet + go test + statusbar self-test
make build      # ./bin/ctp
make completions
```

The mod is checked with `claude plugin validate harnesses/claude-code/plugins/teleprompter` and `claude plugin test harnesses/claude-code/plugins/teleprompter`.

## License

MIT, see [LICENSE](LICENSE).
