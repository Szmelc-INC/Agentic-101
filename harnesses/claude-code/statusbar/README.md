# statusbar-10k

One status line renderer for agent CLIs that pipe a JSON payload to a command: Claude Code, Grok Build, Antigravity CLI. It shows where you are, the model, the context window, and every usage window with its reset time and a live countdown.

```
[user@host project]  │  Opus  │  ctx 18%
  ├─ 5h 35% / 100%  resets 09:31  01:59:59
  └─ 7d 12% / 100%  resets sb 18:51  3d 11:19:59
```

Percentages turn amber at 70% and red at 90%. Countdowns tick every refresh. Weekday names are Polish by default (`pn wt śr cz pt sb nd`); set `"weekdays": "en"` for English.

Single file, Python 3 standard library only. Nothing to install.

## Claude Code

In `~/.claude/settings.json`:

```json
"statusLine": {
  "type": "command",
  "command": "python3 /path/to/Agentic-101/harnesses/claude-code/statusbar/statusbar.py",
  "refreshInterval": 1
}
```

With the Arch package or the Nix flake installed, the command is `statusbar-10k`.

Claude Code sends `rate_limits.five_hour` / `seven_day` (and `seven_day_opus` / `seven_day_sonnet` when present) with `used_percentage` and `resets_at`, plus `workspace.current_dir`, `model` and `context_window`. The script never opens `~/.claude/.credentials.json`.

## Grok Build

`~/.grok/config.toml` (read at startup):

```toml
[ui.status_line]
type = "command"
command = "python3 /path/to/Agentic-101/harnesses/claude-code/statusbar/statusbar.py"
refresh_interval = 1
```

Grok's payload carries no allowance, so for Grok only the script fetches it itself from Grok's billing endpoint, using the token in `$GROK_HOME/auth.json` (default `~/.grok/auth.json`). It fetches at most once per `billing_ttl_s` and caches the result. The token is sent only to that endpoint and never printed. Set `"grok_billing": false` to turn this off.

## Antigravity CLI

`~/.gemini/antigravity-cli/settings.json`:

```json
"statusLine": {
  "type": "command",
  "command": "python3 /path/to/Agentic-101/harnesses/claude-code/statusbar/statusbar.py",
  "enabled": true,
  "padding": 1
}
```

Quota entries (`quota.<bucket>.remaining_fraction`, `reset_time`) become used percentages.

## Harness detection

The first match wins:

1. `$STATUSBAR_10K_HARNESS`: `grok`, `claude`, `antigravity` or `generic`.
2. A `quota` entry with `remaining_fraction` → `antigravity`.
3. `schema_version`, or a `trigger` of `state` / `refresh_interval` → `grok`.
4. A `rate_limits` object → `claude`.
5. Else `generic`.

Windows are cached per harness in `$STATUSBAR_10K_CACHE_DIR` (default `~/.cache/statusbar-10k/`, mode `0600`), so a refresh without limits in its payload still shows the last known ones until they reset.

## Config

Order: `$STATUSBAR_10K_CONFIG`, then `~/.config/statusbar-10k/config.json`, then built-in defaults. The user file is merged over the defaults. `--init` writes the defaults and never overwrites.

| Key | Default | Meaning |
| --- | --- | --- |
| `layout` | `tree` | `tree`, `row`, or `auto` (one row when it fits `$COLUMNS`) |
| `max_lines` | `5` | lines kept; overflow becomes `+N more` |
| `weekdays` | `pl` | `pl`, `en`, or `off` |
| `thresholds.amber` / `.red` | `70` / `90` | color thresholds (used %) |
| `header` | `prefix`, `model`, `context` | first line; also `path`, `branch`, `cost`, `effort` |
| `show_unknown_usage` | `true` | print an explicit unknown line when no window is known |
| `grok_billing` | `true` | allow the Grok allowance fetch |
| `billing_ttl_s` | `60` | seconds between Grok billing requests |
| `context_tokens` | `true` | append `used/window` token counts to the context percent |
| `labels` | see script | window key → short label |

## Commands

```
statusbar.py --self-test     # 23 checks, no network
statusbar.py --demo          # sample output for each harness
statusbar.py --init          # write the default config
statusbar.py --dump FILE     # also save the raw stdin payload (for a new harness)
```

`STATUSBAR_10K_DEBUG=1` prints fetch errors to stderr.
