# agentic: harnesses

A harness is an agent CLI plus the config files it reads under `$HOME`. `config`, `snapshot` and `profile`
only ever touch the paths a harness lists. Every command takes `--json`.

```
agentic harness list [-v]                 known harnesses, config paths, exclusions
agentic harness detect                    harnesses installed here
agentic harness info <name>               paths, detection, binary version (3 s timeout), install methods
agentic harness install <name> [--method id] [--yes] [--dry-run] [--force]
```

`harness install` prints the documented install command and runs nothing. `--yes` executes it with `sh -c`
as your user (never `sudo`). `--dry-run` wins over `--yes`. By default the first method whose tool (`npm`,
`brew`, `curl`, `python`) is on PATH is used; `--method` picks another. If the binary is already on PATH,
`--yes` does nothing unless `--force`. Several methods are `curl | sh` scripts from the vendor: read them first.

## What every harness never captures

Hard exclusions, on every path segment at any depth (see `agentic-profiles.md`): `.credentials.json`,
`*credentials*`, `*.key`, `.env*`, and big or volatile dirs (`projects`, `todos`, `cache`, `debug`,
`history.jsonl`, ...). The harnesses below add, by name and also inside a listed directory:

- `auth.json`, `*oauth*`, `*token*`, `*secret*`, `*.pem`, `mcp-auth.json`
- `node_modules`, `.git`, `*.log`, `*.sqlite*`, `*.db`, `*history*`

The `*token*` and `*secret*` patterns are deliberately broad: a skill or command with such a name is skipped
too. Capture is an allowlist (`Paths`), so a file outside the lists below is never read.

Config files can contain inline API keys that you typed there (`config.toml`, `.aider.conf.yml`). They are
captured as-is into the 0600 store under `$XDG_DATA_HOME/agentic`, and `config show` / `diff` redact common
key patterns. Keep keys in the environment or the tool's own auth file.

## claude-code

- Captured: `~/.claude/` `settings.json`, `CLAUDE.md`, `keybindings.json`, `rules/`, `agents/`, `commands/`,
  `skills/`, `output-styles/`, `plugins/installed_plugins.json`, `plugins/known_marketplaces.json`.
- Never: `.credentials.json`, `projects/`, `todos/`, `plugins/cache`, `history.jsonl`, hard list above.
- Detected: `~/.claude` exists, or `claude` on PATH.
- Install: `curl -fsSL https://claude.ai/install.sh | bash`; `npm install -g @anthropic-ai/claude-code@latest`;
  `brew install --cask claude-code`.
- Source: <https://code.claude.com/docs/en/setup>

## codex (OpenAI Codex CLI)

- Captured: `~/.codex/` `config.toml`, `AGENTS.md`, `AGENTS.override.md`, `prompts/`, `skills/`, `rules/`.
- Never: `auth.json`, `sessions/`, `archived_sessions/`, `log/`, `history.jsonl`, `.system/` (built-in skills),
  `installation_id`, `version.json`, plus the shared list.
- Detected: `~/.codex` exists, or `codex` on PATH. `CODEX_HOME` overrides are not followed (paths are under
  `$HOME`), and `<name>.config.toml` profile layers are not captured.
- Install: `npm install -g @openai/codex`; `brew install --cask codex`;
  `curl -fsSL https://chatgpt.com/codex/install.sh | sh`.
- Source: <https://github.com/openai/codex> (README, `codex-rs` home-dir, config loader and exec-policy sources).

## gemini-cli (Google Gemini CLI)

- Captured: `~/.gemini/` `settings.json`, `GEMINI.md`, `commands/`, `extensions/`, `skills/`, `policies/`.
- Never: `oauth_creds.json`, `google_accounts.json`, `mcp-oauth-tokens*`, `tmp/` (checkpoints), `installation_id`,
  `trustedFolders.json`, plus the shared list.
- Detected: `~/.gemini` exists, or `gemini` on PATH.
- Install: `npm install -g @google/gemini-cli`; `brew install gemini-cli`.
- Source: <https://github.com/google-gemini/gemini-cli> (docs `reference/configuration.md`, `extensions/reference.md`).

## opencode

- Captured: `~/.config/opencode/` `opencode.json`, `opencode.jsonc`, `cli.json`, `tui.json`, `AGENTS.md`,
  `agents/`, `commands/`, `skills/`, `plugins/`, `themes/`, and the older singular `agent/`, `command/`, `plugin/`.
- Never: `auth.json` and everything under `~/.local/share/opencode` (never listed), `kv.json`, `bun.lock*`,
  `package-lock.json`, `node_modules`, plus the shared list.
- Detected: `~/.config/opencode` exists, or `opencode` on PATH. `XDG_CONFIG_HOME` is not followed.
- Install (current docs, "v2"): `npm install -g @opencode/cli`; `brew install anomalyco/tap/opencode-v2`;
  `curl -fsSL https://opencode.ai/v2/install | bash`. The config location is the same as v1.
- Source: <https://opencode.ai/docs> (config, agents, commands, skills, themes pages).

## aider

- Captured: `~/.aider.conf.yml`, `~/.aider.model.settings.yml`, `~/.aider.model.metadata.json`.
- Never: `.aider*history*` (chat, input and LLM history), `.aider.tags.cache*`, `.env` (hard list).
- Detected: one of the three files exists, or `aider` on PATH. Repo-level and cwd-level aider files are out of scope.
- Install: `python -m pip install aider-install && aider-install`; `curl -LsSf https://aider.chat/install.sh | sh`.
- Source: <https://aider.chat/docs/install.html>, <https://aider.chat/docs/config/aider_conf.html>.

## szmelc-code (Szmelc INC)

- Captured: `~/.szmelc/profiles/` — each profile's `settings.json`, `profile.json`, `models-store.json`,
  `mcp.json`, `skills/`, `themes/`, `commands/` (the per-profile agent config).
- Never: `auth.json`, `secrets.env`, `auth-store.json` (the dispatcher's 0600 key store), `sessions/`,
  `cache/`, plus the shared lists.
- Detected: `~/.szmelc` exists, or `szmelc` on PATH. Note the name overlap: Szmelc Core's manager binary is
  also called `szmelc`; either way the `.szmelc` data directory is what proves this harness.
- Install: `git clone https://github.com/Szmelc-INC/szmelc-code`, then in the checkout
  `npm install --ignore-scripts && npm run hydrate:model-data && bun install --cwd cc-engine` and put
  `bin/szmelc` on PATH.
- Source: <https://github.com/Szmelc-INC/szmelc-code> (README, profiles guide).

## Not included

- Grok CLI (xAI "Grok Build"): no official documentation of a user config file or directory was found, only
  third-party guides, so it is not registered. Add it in `internal/harness/builtin.go` once documented.

## Adding a harness

Register a `harness.Harness` in `internal/harness/builtin.go`: `Name`, `Bin`, `Docs`, `Detect` (use
`harness.DetectBy(bin, relPaths...)`), `Paths` (files, or dirs ending in `/`), `Exclude`, `Install`. Then add the
harness to the table tests in `builtin_test.go`: paths, detection, and "no auth file is ever in `Files()`".

## TUI

The Profiles tab (`agentic tui`, key `3`) lists each detected harness's profiles with the active one marked `*`,
file count, age and last snapshot age. `d` shows `profile diff` against live in a scrollable pane. `u` prints
the exact `agentic profile use <name> [-H harness]` command; applying from the TUI is intentionally not
supported yet.
