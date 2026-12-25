---
name: centrala
description: Tune this Claude Code session's own settings in a centrala workspace — add a working dir so cd sticks, allow a command family, set a session env var — via `centrala perm`. Use when a command is blocked by permissions, "Shell cwd was reset" appears, the job needs a directory outside the working dirs, or the session runs in $CENTRALA_WS.
allowed-tools: Bash(centrala *)
---

# Centrala self-configuration

You are (or may be) in a centrala workspace: `$CENTRALA_WS` is set, or the cwd is under `~/.centrala/ws/`.
Its `CLAUDE.md` grants a standing authorization to change **this session's** settings when the job needs it
and the change is clearly safe. Changes apply in ~2 s (Claude Code hot-reloads the settings file).

## Recipes
| Problem | Fix |
|---|---|
| `Shell cwd was reset to …` after `cd X` | `centrala perm add-dir X -r "why"` then `cd X` again |
| Reads/edits outside the working dirs keep prompting | `centrala perm add-dir DIR -r "why"` |
| A narrow command family keeps prompting (`docker compose …`) | `centrala perm allow 'Bash(docker compose *)' -r "why"` |
| Something must never happen in this session | `centrala perm deny 'Bash(git push --force *)'` |
| Later Bash calls need an env var | `centrala perm env KEY=VALUE` |
| A change was wrong | `centrala perm undo` · history: `centrala perm log` |

## Rules
- Always give `-r "reason"`; it lands in `logs/settings.md`.
- Exit code 3 = the guardrails refused (allows that run arbitrary commands, blanket file rules or ones reaching
  agent config/rc files/keys, auth/secret/code-injection env vars, `set` keys outside the reviewed list, `/`,
  system roots).
  Do not work around a refusal: ask the user a yes/no question instead.
- `--base` changes every future centrala session: only for generic, clearly safe rules, and list them in your
  final report.
- Model, effort and the project dir can't change live: suggest `/model` / `/effort`, or `centrala resume`.
- Finish the mission with `centrala done "one-line outcome"`.
