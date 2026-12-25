# agentic: config, snapshots, profiles

Switch a harness (an agent CLI such as Claude Code) between named config bundles, and take any change
back. Every command takes `--json`. The harness argument is optional and defaults to `claude-code`.

## Commands

```
agentic harness list [-v]                         known harnesses, config paths, exclusions
agentic harness detect                            harnesses installed here
agentic config list [harness]                     live config files: path, size, mode, short sha256
agentic config show [harness] [path]              path overview, or one file (secrets redacted)
agentic config diff [harness] [id|latest|profile:<name>]   that -> live (default: latest snapshot)
agentic snapshot create [harness] [label]
agentic snapshot list [harness]
agentic snapshot diff [harness] <id> [id2|live]
agentic snapshot restore [harness] <id> [--exact] [--dry-run]
agentic snapshot prune [harness] [--keep 20] [--dry-run]
agentic profile list|show <name>|new <name> [--from live|<id>|latest|profile:<name>]
agentic profile use <name> [--exact] [--dry-run]
agentic profile diff <name> [live|<profile>|snapshot:<id>]
agentic profile delete <name> [--force]
(profile takes -H/--harness, default claude-code)
```

Typical switch:

```
agentic profile new work                 # save the current config
agentic profile use personal --dry-run   # see the plan
agentic profile use personal --exact     # switch; prints the undo command
agentic snapshot restore claude-code 20261225-173000-pre-profile-personal --exact   # undo
```

## What a harness owns

`claude-code` owns only these paths under `$HOME`, and only those that exist:
`.claude/settings.json`, `.claude/CLAUDE.md`, `.claude/keybindings.json`, `.claude/rules/`,
`.claude/agents/`, `.claude/commands/`, `.claude/skills/`, `.claude/output-styles/`,
`.claude/plugins/installed_plugins.json`, `.claude/plugins/known_marketplaces.json`.
Nothing outside these paths is ever read into a snapshot, written or deleted.

## Never captured

These exclusions are hard-coded and apply to every path segment, at any depth. A harness definition
cannot turn them off.

- Secrets: `.credentials.json`, `*credentials*`, `*.key`, `.env*`. The match ignores case.
- Big or volatile data: `projects/`, `todos/`, `shell-snapshots/`, `statsig/`, `cache/`, `plugins/cache/`,
  `plugins/marketplaces/`, `history.jsonl`, `ide/`, `jobs/`, `debug/`.

An excluded file is never captured, never written, and never deleted, not even by `--exact`. One
consequence: a skill or command dir that has one of these names (for example `skills/debug/`) is not
captured either.

## Layout

```
$XDG_DATA_HOME/agentic/                 (default ~/.local/share/agentic, mode 0700)
  snapshots/<harness>/<id>/manifest.json
  snapshots/<harness>/<id>/files/<path relative to $HOME>
  profiles/<harness>/<name>/manifest.json + files/...    same format
  profiles/<harness>/active                              name of the active profile
```

- Snapshot ids have the form `YYYYMMDD-HHMMSS[-label]`. A second snapshot in the same second gets `-2`,
  `-3`, and so on.
- The manifest lists each entry's `path`, `sha256`, `size`, `mode` (octal) and, for symlinks, `link`.
- Stored files are 0600. Every snapshot is built in a `.tmp-*` dir and renamed into place, so a crash
  never leaves a half-written snapshot.

## Safety model

- **Undo point first.** Before `snapshot restore` or `profile use` writes anything, it saves a
  `pre-restore` or `pre-profile-<name>` snapshot and prints the command that undoes the change. Undo with
  `--exact`, so that files the change added are removed again. A dry run, or a plan with nothing to
  change, creates no snapshot.
- **Two phases.** Phase 1 writes nothing:
  - It checks every stored sha256. A corrupt store is refused.
  - It validates every manifest path. A path must be clean and relative (no `..`, not absolute), and it
    must lie inside the harness paths and not be excluded. Any other entry is skipped and never written.
  - It detects conflicts: a directory where a file must go, or a symlinked parent. Either one makes the
    whole run refuse.

  Phase 2 writes only what differs in content, mode or link target.
- **Atomic writes.** Each file is written to a temp file in the same dir, fsynced, chmodded to the mode
  in the manifest, then renamed over the old file.
- **Symlinks are never followed.** A symlink, including a symlinked skill dir, is captured as a link,
  and its target's content is not stored. On restore the link is recreated. Nothing is ever written
  through a symlink. A symlinked `~/.claude` itself is treated as your layout and is followed.
- **`--exact`** also removes live files inside the harness paths that the source lacks. It removes only
  regular files and symlinks, never directories and never excluded files. Without `--exact`, extra live
  files are kept.
- **Delete.** `profile delete` refuses the active profile unless you pass `--force`. Before deleting, it
  copies the profile into the snapshot store and prints `agentic profile new <name> --from <id>` to
  bring it back.
- **Redacted display.** `config show` and the text diffs redact values whose keys look like
  keys, tokens or secrets (JSON or `NAME=value`), plus well-known token shapes (`sk-ant-…`, `ghp_…`,
  and similar). Stored files are never altered. A change that only touches secret values is reported as
  "only redacted values differ".
- **Prune** keeps at least the newest snapshot (`--keep` is 1 or more).

## Known limits

- The content behind a symlink is not versioned. Keep it in its own repo.
- There is no lock against two `agentic` writers running at the same time.
- Only Claude Code is built in. More harnesses (Codex, Gemini CLI, …) plug into `internal/harness` in
  M6.
