# centrala — central Claude Code sessions

`centrala` (alias `hq`) starts a "central general" Claude Code session for any mission, from any
directory, in its own workspace. You stop launching Claude from `~` (where trust isn't saved and
every `cd` gets reset). Instead you get a session that has enough reach to do sysadmin, multi-repo
or research work, and that can widen its own settings when the job needs it, with a log and undo.

```sh
centrala init --trust                     # once: ~/.centrala (base settings, CLAUDE.md, git root, trust)
eval "$(centrala shell-init zsh)"         # in ~/.zshrc: hq alias, hqcd, completion (also bash, fish)

hq "clean up ~/Downloads and write a report"
hq -m sonnet -e high --bg "bump Go deps in every repo under ~/code"
hq ls                                     # workspaces, newest last
hq resume [WS]                            # continue the last session of a workspace (default: newest)
hqcd [WS]                                 # cd into a workspace
hq tui                                    # browse, resume (enter), mark done (d) — the agentic TUI tab
```

## Layout

```
~/.centrala/                 a git repo: trust is keyed on its root, so one trust covers every workspace
  settings.json              base settings (passed with --settings): working dirs, deny rules, shell, hooks
  CLAUDE.md                  the rules every workspace session follows (loaded via the parent-dir chain)
  GOALS.md                   long-lived goals across missions
  config.json                optional launcher config (see below)
  ws/<YYYYMMDD-HHMM>-<slug>/ one per mission
    MISSION.md               created / status / launched_from + the mission text + outcome
    TASKS.md, logs/          session board and logs
    .claude/settings.local.json   session settings, seeded with CENTRALA_WS / CENTRALA_ROOT
```

What a session gets:

| Friction in a plain session | What centrala does |
| --- | --- |
| `Shell cwd was reset to …` after `cd` | Home, `/tmp` and every `init --dir` are working dirs, so `cd` sticks |
| Interactive aliases (`mv -i`, `ls --color`) break or hang commands | The Bash tool runs non-interactive bash (`CLAUDE_CODE_SHELL`), so no aliases |
| Helpers have to be sourced in every command | `init --preload FILE` sources them before every Bash call (SessionStart → `CLAUDE_ENV_FILE`) |
| A trust dialog for every new folder | The root is a git repo trusted once (`--trust`, or accept the dialog on the first run) |
| Each folder has its own auto memory | `init --memory DIR` sets one `autoMemoryDirectory` for all workspaces |
| A blocked command means waiting for a human | `centrala perm …` lets the agent widen its own session, with guardrails |

## Self-configuration: `centrala perm`

Runs inside a session (or from any shell with `--ws NAME`). Each change edits
`<ws>/.claude/settings.local.json`, which Claude Code reloads within seconds, with no restart.

```sh
centrala perm add-dir /mnt/data -r "dataset lives there"   # cd sticks, reads/edits in scope
centrala perm allow 'Bash(docker compose *)' -r "stack"    # also ask / deny
centrala perm env GOFLAGS=-mod=mod                         # later Bash calls
centrala perm set includeCoAuthoredBy false                # any other top-level key
centrala perm show | log | undo                            # inspect, history, revert the last change
centrala perm --base allow 'Bash(make *)'                  # base: sessions started from now on
```

Every write is atomic, backed up (`.claude/.settings-history/`) and logged (`logs/settings.md`).
The guardrails refuse the following changes and exit with code 3, which means "ask the user instead":

- blanket allows (`Bash`, `Bash(*)`, `*`) and allows that are blanket in practice: `sudo`/`pkexec`/`su`/`doas`,
  shells, interpreters (`python`, `node`, …), also behind `env`/`exec`/`nohup`;
- env keys for auth, routing or secrets (`ANTHROPIC_*`, `*_TOKEN`, `*_API_KEY`, `AWS_*`, …);
- `hooks`, `*Helper`, `statusLine`, login keys via `set`;
- `/` as a working dir, and system roots (`/etc`, `/usr`, …) unless you pass `--force`;
- removing a base deny rule.

The generated `CLAUDE.md` gives sessions a standing authorization to make safe, job-required changes
on their own, scoped to the workspace. Destructive or outward-facing actions still need the user's OK.

## Claude Code plugin

`/plugin marketplace add Szmelc-INC/Agentic-101` → `/plugin install centrala@agentic-101` adds:

- a SessionStart hook that injects the mission, where it was launched from, and the settings the session already
  added (silent outside workspaces);
- the `centrala` skill (recipes: sticky `cd`, narrow allows, env; stop at refusals);
- `/centrala:perm …`, `/centrala:status`, `/centrala:done "outcome"`.

## Reference

| Command | Does |
| --- | --- |
| `centrala [flags] [MISSION…] [-- CLAUDE-ARGS…]` | new workspace + `claude` in it (`-s` slug, `-m` model, `-e` effort, `--bg`, `--dry-run`) |
| `centrala new …` | the same, for missions whose first word is a subcommand name |
| `ls [-a] [--active] [--names]` | list workspaces |
| `resume [WS] [-- ARGS]` | `claude --continue` in a workspace |
| `path [WS]` · `show [WS]` | path · mission + session settings |
| `done [NOTE…] [--ws WS]` | mark done (status, finished, outcome) |
| `perm …` | see above |
| `init` | `--dir`, `--memory`, `--preload`, `--mode`, `--shell`, `--trust`, `--force` |
| `doctor` | checks claude, root, base settings, git root, trust, shell, hq |
| `shell-init zsh\|bash\|fish` | `hq` alias, `hqcd`, completion wiring |
| `completion zsh\|bash\|fish` | completion script (also binds `hq`) |
| `tui` | `agentic tui` opened on the Centrala tab |

`WS` is a workspace name, a unique substring of it, or `-` for the newest. Every command takes `--json`,
`--no-color` and `--root` (default `$CENTRALA_ROOT` or `~/.centrala`).

`config.json` (optional, in the root): `claude` (binary), `shell` / `no_shell`, `name_prefix` (default `hq:`),
`model`, `effort`, `extra_args`.

## Limits

- The reset target of the cwd is the workspace, and it can't move during a session. `perm add-dir` plus a sticky `cd`
  is the equivalent; `centrala resume` relaunches in the same workspace.
- Model and effort can't change live from a tool: use `/model` and `/effort`.
- `init --trust` rewrites `~/.claude.json` once (atomically, keeping every other key). A session running at the
  same moment can overwrite it, so run it while no other sessions are open, or accept the dialog on the first run.
