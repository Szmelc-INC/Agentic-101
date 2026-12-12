# teleprompter

![license](https://img.shields.io/badge/license-MIT-105c5c) ![claude code](https://img.shields.io/badge/Claude%20Code-mod-1f8a8a) ![version](https://img.shields.io/badge/version-0.2.0-c0c0c0)

A Claude Code mod that pins Claude's short step-by-step narration ("Now I read the config…", "Running the tests…") in a fixed strip above the prompt, so you can read it at your own pace instead of chasing it up the scrolling transcript. Step back and forth through a timeline, hold on one line while new ones queue up, and open the full history in a side pane.

```
 LIVE  7/23 14:02:11 → Edit · Bash                      k: older j: newer g: live e: more t: list x: hide
▍Now I patch the parser so empty lines are skipped, then rerun the failing test.
▍
▍
❯ _
```

## What it does

- **Live, from the chat itself.** Each text block of Claude's response is taken from the conversation the moment it is appended (`session.append`), before its tools run; no transcript file is read or polled. The tools the step then calls are added to the entry as they come. Final answers are kept too (configurable). Subagents are skipped unless you turn them on.
- **This conversation only.** Entries belong to the session they came from. Several Claude Code windows each show their own; `/clear` empties the strip at once, and after a resume it shows that conversation's own past.
- **LIVE or HOLD.** In LIVE the strip follows the newest entry. Step back and it switches to HOLD: new narration no longer moves the view, and a `+N newer` counter shows how far behind you are.
- **Fixed height.** The strip always takes the same number of rows (3 by default), so the prompt never jumps. Long entries are cut with `…`. Press `e` to expand, or read them in full in the timeline pane.
- **Timeline pane.** `/tele list` (or `t`) opens every entry. In fullscreen it docks beside the transcript, and inline otherwise. Press an entry to jump to it.
- **Backfill.** When loaded mid-session, or on switching to another conversation, it seeds the timeline from that conversation's messages as the session holds them.
- **Steps aside for `ctp`.** In a Claude started by [`ctp split`](../../README.md#ctp--teleprompter-on-top) (env `CTP_STRIP=1`) the band starts hidden, since the strip is already on top. `/tele` still shows it.

## Keys

| Where | Key | Does |
| --- | --- | --- |
| prompt | `ctrl+up` / `alt+up` | older entry (HOLD) |
| prompt | `ctrl+down` / `alt+down` | newer entry; reaching the newest re-arms LIVE |
| prompt | `ctrl+x ctrl+a` | collapse or expand the whole band (built in) |
| prompt | `ctrl+x tab` | focus the strip; `esc` gives focus back |
| strip focused | `k` / `j` | older / newer |
| strip focused | `g` | back to LIVE |
| strip focused | `e` | expand or shrink the entry |
| strip focused | `t` | open the timeline pane |
| strip focused | `x` | hide (`/tele` shows it again) |

The prompt chords work through engine keybinding actions that do nothing at an idle prompt (`app:diffFileListUp` and `app:diffFileListDown`, bound by default to `ctrl/alt+up/down`). In the diff panel those keys keep their normal job.

To add a chord for **LIVE**, bind one to `app:toggleDiffPreSession` in `~/.claude/keybindings.json`:

```json
{
  "$schema": "https://www.schemastore.org/claude-code-keybindings.json",
  "bindings": [
    { "context": "Global", "bindings": { "ctrl+x l": "app:toggleDiffPreSession" } }
  ]
}
```

## Commands

```
/tele             show / hide              /tele list    timeline pane
/tele prev [n]    step back n entries      /tele next    step forward
/tele live        follow the newest        /tele first   oldest entry
/tele clear       empty the timeline       /tele export  write ./teleprompter-<time>.md
/tele help
```

(`/tp` is already a built-in Claude Code command, so this mod uses `/tele`.)

## Options

Set the options in `/config` (each one is a row there) or in `settings.json` under `pluginConfigs.teleprompter`:

| Option | Default | |
| --- | --- | --- |
| `rows` | `3` | text rows the strip keeps (1–12) |
| `max_entries` | `500` | timeline length |
| `include_final` | `true` | record final answers |
| `include_subagents` | `false` | record subagent narration |
| `start_hidden` | `false` | start each session hidden (`/tele` shows it); hiding with `x` or `/tele off` lasts only for the session |
| `show_buttons` | `true` | key hints in the header |
| `action_prev` / `action_next` / `action_live` | `app:diffFileListUp` / `app:diffFileListDown` / `app:toggleDiffPreSession` | engine actions the strip's buttons answer; `none` disables |
| `color_accent` | `#1f8a8a` | bar, tools, counters |
| `color_live` | `#7fffd4` | LIVE badge (black text) |
| `color_muted` | `#c0c0c0` | HOLD badge, secondary text |

## Install

At the prompt of a Claude Code terminal session:

```
/plugin install teleprompter --marketplace Szmelc-INC/Szajs-4-Claude
```

Answer `y` to add the marketplace, then pick a scope. From a shell:

```
claude plugin install teleprompter --marketplace Szmelc-INC/Szajs-4-Claude
```

Install from a local checkout (edits apply after `/reload-plugins`):

```
claude plugin marketplace add /path/to/Szajs-4-Claude
claude plugin install teleprompter@szajs-4-claude
```

Try it for one session without installing:

```
claude --plugin-dir /path/to/Szajs-4-Claude/plugins/teleprompter
```

## Limits

- Claude Code gives mods no slot above the transcript. The strip lives in the pinned band directly above the prompt, the closest fixed place. It never scrolls away. For a strip at the very top use [`ctp split`](../../README.md#ctp--teleprompter-on-top) instead.
- Plain `alt+,`-style chords don't work (observed in tmux): they reach the prompt as ordinary characters. That is why the prompt chords go through engine actions.

## Develop

```
claude plugin validate .
claude plugin test .
```

MIT licensed, see [LICENSE](../../LICENSE).
