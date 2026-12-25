# budget-hook

`budget_hook.py` records the usage windows Claude Code sends to the status
line, so `claude-budget --source snapshots` (and the burn-rate history used by
`now`, `history` and `watch`) has data without making any request.

Claude Code pipes a JSON payload to the statusline command on every refresh.
Its `rate_limits` object carries the windows:

```json
"rate_limits": {
  "five_hour": {"used_percentage": 56, "resets_at": 1797630600},
  "seven_day": {"used_percentage": 90, "resets_at": 1797735600}
}
```

The hook appends at most one snapshot per 60 s (otherwise a single `os.stat`
on the hot path) to `$XDG_DATA_HOME/claude-budget/snapshots.jsonl`
(default `~/.local/share/claude-budget/snapshots.jsonl`):

```json
{"ts":…,"h5":56.0,"h5_reset":…,"d7":90.0,"d7_reset":…,"model":"…","session":"…","windows":{…}}
```

Reset values are normalized to absolute UTC epochs (`resets_at`, `reset_time`
or relative `reset_in_seconds`). Without `rate_limits` nothing is written. The
key/type shape of the last payload (no values) goes to `payload-keys.json`
next to it, for diagnosis.

## Install

Copy the module somewhere stable (the Arch package and the flake install it to
`/usr/lib/claude-budget/` and `$out/lib/claude-budget/`):

```sh
install -Dm644 budget_hook.py ~/.local/lib/claude-budget/budget_hook.py
```

Then call it from your statusline script, right after it parsed stdin into
`payload` (two guarded lines; the hook never prints and never raises):

```python
    try: sys.path.append(os.path.expanduser("~/.local/lib/claude-budget")); import budget_hook; budget_hook.record(payload)
    except Exception: pass
```

Measured overhead is about 1 ms. If the statusline script is replaced (for
example by an update), re-add those two lines; `claude-budget now --source
snapshots` reporting "no snapshots" or a stale last sample while Claude Code is
open is the symptom.

## Limits

Snapshots only arrive while a Claude Code UI is open, and they reflect the
last API response of that session. Usage from other sessions or from claude.ai
shares the same limits but shows up late, so snapshots lag and undercount.
That is why `claude-budget` prefers its live sources (`--source auto`, the
default: the free usage endpoint, then the probe) and uses snapshots for
history and as a fallback.

Older installs wrote to `~/.local/state/szmelc-budget/snapshots.jsonl`;
`claude-budget` reads that file while the new one does not exist yet.
