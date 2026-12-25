"""claude-budget statusline hook: throttled usage snapshots.

Called from the Claude Code statusline script with the parsed stdin payload:

    try: sys.path.append(os.path.expanduser("~/.local/lib/claude-budget")); import budget_hook; budget_hook.record(payload)
    except Exception: pass

Stdlib only. Never raises, never prints. The hot path is a single os.stat on a
stamp file; at most one snapshot per THROTTLE seconds is appended (across all
statusline processes) to $XDG_DATA_HOME/claude-budget/snapshots.jsonl
(default ~/.local/share/claude-budget/snapshots.jsonl).
"""

from __future__ import annotations

import datetime as _dt
import json
import os
import time

STATE_DIR = os.path.join(
    os.environ.get("XDG_DATA_HOME") or os.path.expanduser("~/.local/share"), "claude-budget"
)
SNAPSHOTS = os.path.join(STATE_DIR, "snapshots.jsonl")
STAMP = os.path.join(STATE_DIR, ".hook-stamp")
KEYS_FILE = os.path.join(STATE_DIR, "payload-keys.json")
THROTTLE = 60.0


def _reset_epoch(entry: dict, now: float):
    """Absolute UTC epoch of a window reset, from resets_at / reset_time / reset_in_seconds."""
    for key in ("resets_at", "reset_time", "reset_in_seconds"):
        if key not in entry:
            continue
        value = entry.get(key)
        if value is None or isinstance(value, bool):
            return None
        if isinstance(value, str):
            text = value.strip()
            try:
                value = float(text)
            except ValueError:
                try:
                    parsed = _dt.datetime.fromisoformat(text.replace("Z", "+00:00"))
                except ValueError:
                    return None
                if parsed.tzinfo is None:
                    parsed = parsed.replace(tzinfo=_dt.timezone.utc)
                return int(parsed.timestamp())
        if isinstance(value, (int, float)):
            number = float(value)
            if key == "reset_in_seconds" or number < 1_000_000_000:
                number += now
            elif number > 100_000_000_000:  # milliseconds
                number /= 1000.0
            return int(number)
        return None
    return None


def _shape(value, depth: int = 0):
    """Key/type skeleton of a payload, no values (for diagnosis only)."""
    if isinstance(value, dict) and depth < 3:
        return {str(k): _shape(v, depth + 1) for k, v in value.items()}
    return type(value).__name__


def _snapshot(payload: dict, now: float):
    limits = payload.get("rate_limits")
    if not isinstance(limits, dict):
        return None
    windows = {}
    for key, entry in limits.items():
        if not isinstance(entry, dict) or "used_percentage" not in entry:
            continue
        try:
            pct = float(entry["used_percentage"])
        except (TypeError, ValueError):
            continue
        windows[str(key)] = {"pct": round(pct, 2), "reset": _reset_epoch(entry, now)}
    if not windows:
        return None
    model = payload.get("model")
    if isinstance(model, dict):
        model = model.get("id") or model.get("display_name")
    snap = {"ts": int(now)}
    five, seven = windows.get("five_hour") or {}, windows.get("seven_day") or {}
    snap["h5"] = five.get("pct")
    snap["h5_reset"] = five.get("reset")
    snap["d7"] = seven.get("pct")
    snap["d7_reset"] = seven.get("reset")
    snap["model"] = model if isinstance(model, str) else None
    snap["session"] = payload.get("session_id")
    snap["windows"] = windows
    return snap


def record(payload) -> None:
    try:
        now = time.time()
        try:
            if now - os.stat(STAMP).st_mtime < THROTTLE:
                return
        except OSError:
            pass
        os.makedirs(STATE_DIR, exist_ok=True)
        with open(STAMP, "a"):
            pass
        os.utime(STAMP, (now, now))
        if not isinstance(payload, dict):
            return
        try:
            tmp = KEYS_FILE + ".tmp"
            with open(tmp, "w") as handle:
                json.dump({"ts": int(now), "shape": _shape(payload)}, handle)
            os.replace(tmp, KEYS_FILE)
        except OSError:
            pass
        snap = _snapshot(payload, now)
        if snap is None:
            return
        line = (json.dumps(snap, separators=(",", ":")) + "\n").encode()
        fd = os.open(SNAPSHOTS, os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o600)
        try:
            os.write(fd, line)
        finally:
            os.close(fd)
    except Exception:
        pass
