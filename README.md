# Szajs-4-Claude

[![CI](https://github.com/Szmelc-INC/Szajs-4-Claude/actions/workflows/ci.yml/badge.svg)](https://github.com/Szmelc-INC/Szajs-4-Claude/actions/workflows/ci.yml)
![license](https://img.shields.io/badge/license-MIT-105c5c)
![go](https://img.shields.io/badge/Go-1.24+-1f8a8a)
![python](https://img.shields.io/badge/Python-3.9+-c0c0c0)
![claude code](https://img.shields.io/badge/Claude%20Code-add--ons-1f8a8a)

Odds and ends that make [Claude Code](https://code.claude.com) nicer to sit in front of.

| | What | Where |
| --- | --- | --- |
| **ctp** | Teleprompter on top: Claude's step-by-step narration in a pinned tmux strip above the session | [`cmd/ctp`](cmd/ctp), [`internal/`](internal) |
| **teleprompter** | The same idea as a Claude Code mod, drawn inside the CLI above the prompt | [`plugins/teleprompter`](plugins/teleprompter) |
| **statusbar-10k** | Status line with 5h / 7d limits, reset times and live countdowns | [`statusbar`](statusbar) |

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

If the [teleprompter mod](plugins/teleprompter) is installed, Claude started by `ctp split` gets `CTP_STRIP=1` and the mod hides its own band above the prompt, so the narration is shown once, on top.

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

The [teleprompter mod](plugins/teleprompter) needs no tmux and no alias: it runs inside a plain `claude`, takes the narration straight from the conversation as it is written, and keeps each session's own, pinned above the prompt. `ctp` reads Claude Code's own session transcripts (`~/.claude/projects/<dir>/<session>.jsonl`, or under `$CLAUDE_CONFIG_DIR`), so it needs no plugin and works with any Claude Code session, resumed ones included. Subagent narration and final answers are switchable.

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
git clone https://github.com/Szmelc-INC/Szajs-4-Claude && cd Szajs-4-Claude/packaging/arch
makepkg -si
```

It installs `ctp` with its zsh/bash/fish completions, `statusbar-10k`, and the teleprompter mod under `/usr/share/szajs-4-claude/`.

**Nix**

```sh
nix run github:Szmelc-INC/Szajs-4-Claude -- split
nix profile install github:Szmelc-INC/Szajs-4-Claude
```

**Go**

```sh
go install github.com/Szmelc-INC/Szajs-4-Claude/cmd/ctp@latest
```

**Claude Code mod** (the in-CLI strip), at the Claude Code prompt:

```
/plugin install teleprompter --marketplace Szmelc-INC/Szajs-4-Claude
```

**Status line:** see [statusbar/README.md](statusbar/README.md).

## Develop

```sh
make test       # go vet + go test + statusbar self-test
make build      # ./bin/ctp
make completions
```

The mod is checked with `claude plugin validate plugins/teleprompter` and `claude plugin test plugins/teleprompter`.

## License

MIT, see [LICENSE](LICENSE).
