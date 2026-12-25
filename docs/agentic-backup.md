# agentic: backups

Archive harness configs, project session boards and the agentic data dir. Archives can be encrypted,
are kept under a retention policy, and run on a schedule. Every command takes `--json`.

## Commands

```
agentic backup run [--scope S]... [-l label] [--encrypt] [--prune-keep N] [--prune-older 30d]
agentic backup list
agentic backup verify <id|latest> [--no-prompt]
agentic backup restore <id|latest> [--scope S]... [--to DIR] [--dry-run] [--exact]
agentic backup prune [--keep N] [--older-than 30d] [--dry-run]
agentic backup schedule install [--every daily|weekly|hourly|monthly|<OnCalendar>] [--scope S]... [--prune-keep 14] [--encrypt]
agentic backup schedule remove
agentic backup schedule status
```

## Scopes

| Scope | What | Notes |
|---|---|---|
| `harness:<name>` | the harness config set (see `agentic harness list -v`) | the same files a snapshot captures; `harness` alone = `claude-code` |
| `sessions[:<root>]` | `<root>/.sessions/` | `sessions` alone = `--root` / the git toplevel of the cwd; stored as an absolute path |
| `data` | `$XDG_DATA_HOME/agentic` | without `backups/` itself |

Default (no `--scope`): `harness:claude-code` plus `sessions:<project root>` if that root has a `.sessions/` dir.
`--scope` repeats, or takes a comma list (`--scope harness,data`).

## Files

```
<data>/backups/<id>.tar.gz[.gpg|.age]   id = YYYYMMDD-HHMMSS[-label] (-2, -3 ... if taken)
<data>/backups/index.json               id, time, scopes, file, path, size, sha256, files, encrypted
```

The first archive entry is `MANIFEST.json`, which lists the scopes with their archive prefix and source dir. Every other entry
is `<prefix>/<rel>`, for example `harness/claude-code/.claude/settings.json`, `sessions/<id>/TASKS.md` or
`data/profiles/...`. `restore --to DIR` mirrors this layout under `DIR`.

## Safety

- Secrets are never archived, in any scope: any path segment matching `.credentials.json`, `*credentials*`, `*.key` or
  `.env*`. Harness scopes also drop the volatile dirs (`projects/`, `cache/`, ...). Symlinks are stored as links and
  never followed.
- Archives are written to `.tmp-*` and renamed. The index is updated atomically. `sha256` is computed over the bytes
  on disk, after encryption.
- `restore` first checks the sha256. It then extracts everything into a private staging dir, and rejects the whole
  archive if any entry:
  - has an absolute path or a `..` component;
  - is outside its scope or is a secret;
  - is a hardlink, a device or a fifo;
  - is a duplicate;
  - sits under a symlink, or would be written through a symlinked parent.

  Nothing outside the staging dir is touched until every entry has passed.
- Restoring in place always takes an undo point first:
  - harness scopes go through `snapshot.Apply`: a pre-restore snapshot, atomic writes, in-scope paths only. The undo
    is `agentic snapshot restore <harness> <pre> --exact`.
  - sessions and data scopes are planned first. If anything changes, a `pre-restore` backup of those scopes is taken,
    then files are written atomically. The undo is `agentic backup restore <pre> --scope <scope> --exact`.
- `--exact` also deletes files of the scope that the backup lacks. It only deletes regular files and links, never
  directories, secrets or `backups/`.
- `prune` always keeps the newest `--keep N`. Of the rest it removes those older than `--older-than` (all of them if
  `--older-than` is not given). The newest backup is never removed. The index is rewritten before archives are
  deleted.

## Encryption

`--encrypt` pipes the tar.gz through an external tool found on `PATH`:

| Env | Tool | Decrypt |
|---|---|---|
| `AGENTIC_BACKUP_RECIPIENT=age1...` | `age -e -r` (or `gpg --encrypt -r` without age) | `AGENTIC_BACKUP_IDENTITY=<age key file>` |
| `AGENTIC_BACKUP_PASSPHRASE=...` | `gpg --symmetric --cipher-algo AES256`; the passphrase goes on fd 3, never on argv | the same variable |
| neither | `gpg --symmetric` (pinentry prompt), or `age -p` (terminal prompt) | prompts |

age cannot read a passphrase from the environment. For unattended age backups, use a recipient. If neither tool is
installed, `--encrypt` fails with a clear error. `verify --no-prompt` and the TUI only check the sha256 of an
encrypted archive when no key is in the environment.

## Schedule

`schedule install` writes `~/.config/systemd/user/agentic-backup.{service,timer}` (respects `XDG_CONFIG_HOME`), then
runs `systemctl --user daemon-reload` and `systemctl --user enable --now agentic-backup.timer`. `ExecStart` is the
absolute path of the running binary plus `backup run --scope ... --prune-keep N`. The service reads the optional
`~/.config/agentic/backup.env` (keep it at mode 0600) for the encryption variables, so secrets never go into a unit
file. Without `systemctl`, nothing is written and a crontab line is printed instead (named `--every` values only).
Templates: `packaging/systemd/agentic-backup.{service,timer}`.

## TUI

Tab `[4] Backups` lists id, age, size, files, encryption, verification state and scopes. Keys:

- `j`/`k` select a backup;
- `v` verifies the selected backup in the background;
- `/` filters.

Restore stays CLI-only: the tab shows the command to run.
