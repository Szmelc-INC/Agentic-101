#!/usr/bin/env python3
"""statusbar-10k — one status row for every harness that pipes JSON on stdin.

Facts about wiring and config live next to this file:
  ../SKILL.md
  ../references/wiring.md
  ../references/config.md

Change BILLING_URL and the auth/JSON parsing only in this file.
"""
from __future__ import annotations

import datetime as dt
import json
import os
import re
import sys
import tempfile
import urllib.error
import urllib.request
from pathlib import Path

BILLING_URL = "https://cli-chat-proxy.grok.com/v1/billing?format=credits"
FETCH_TIMEOUT_S = 3

GREEN = "\033[32m"
YELLOW = "\033[33m"
RED = "\033[31m"
DIM = "\033[2m"
CYAN = "\033[36m"
BOLD = "\033[1m"
ACCENT = "\033[38;2;31;138;138m"  # #1f8a8a
RESET = "\033[0m"

WEEKDAYS_PL = ("pn", "wt", "śr", "cz", "pt", "sb", "nd")
WEEKDAYS_EN = ("Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun")

# Lower sorts first. Unknown keys follow, alphabetically.
WINDOW_PRIORITY = {
    "five_hour": 10,
    "hourly": 20,
    "daily": 30,
    "seven_day": 40,
    "seven_day_sonnet": 50,
    "seven_day_opus": 60,
    "billing": 70,
}

DEFAULTS: dict = {
    "layout": "tree",
    "max_lines": 5,
    "weekdays": "pl",
    "thresholds": {"amber": 70, "red": 90},
    "header": ["prefix", "model", "context"],
    "show_unknown_usage": True,
    "grok_billing": True,
    "billing_ttl_s": 60,
    "context_tokens": True,
    "labels": {
        "five_hour": "5h",
        "seven_day": "7d",
        "seven_day_opus": "7d opus",
        "seven_day_sonnet": "7d sonnet",
        "daily": "24h",
        "hourly": "1h",
        "default": "quota",
        "gemini": "quota",
        "api_key_default": "quota",
        "billing": "allowance",
    },
}

ANSI_RE = re.compile(r"\033\[[0-9;]*m")


def strip_ansi(text: str) -> str:
    return ANSI_RE.sub("", text)


def script_dir() -> Path:
    return Path(__file__).resolve().parent


def user_config_path() -> Path:
    override = os.environ.get("STATUSBAR_10K_CONFIG")
    if override:
        return Path(override).expanduser()
    return Path.home() / ".config" / "statusbar-10k" / "config.json"


def cache_dir() -> Path:
    override = os.environ.get("STATUSBAR_10K_CACHE_DIR")
    if override:
        return Path(override).expanduser()
    return Path.home() / ".cache" / "statusbar-10k"


def merge(base: dict, over: dict) -> dict:
    out = dict(base)
    for key, value in over.items():
        if isinstance(value, dict) and isinstance(out.get(key), dict):
            out[key] = merge(out[key], value)
        else:
            out[key] = value
    return out


def load_config() -> dict:
    cfg = json.loads(json.dumps(DEFAULTS))
    path = user_config_path()
    if os.environ.get("STATUSBAR_10K_CONFIG") or path.is_file():
        try:
            loaded = json.loads(path.read_text())
        except (OSError, json.JSONDecodeError):
            loaded = None
        if isinstance(loaded, dict):
            cfg = merge(cfg, loaded)
    layout = cfg.get("layout")
    if layout not in ("tree", "row", "auto"):
        cfg["layout"] = "tree"
    try:
        cfg["max_lines"] = max(1, int(cfg.get("max_lines") or 1))
    except (TypeError, ValueError):
        cfg["max_lines"] = 5
    if cfg.get("weekdays") not in ("pl", "en", "off"):
        cfg["weekdays"] = "pl"
    thresholds = cfg.get("thresholds")
    if not isinstance(thresholds, dict):
        thresholds = {}
        cfg["thresholds"] = thresholds
    for name, fallback in (("amber", 70), ("red", 90)):
        try:
            thresholds[name] = float(thresholds.get(name, fallback))
        except (TypeError, ValueError):
            thresholds[name] = float(fallback)
    try:
        cfg["billing_ttl_s"] = max(1, int(cfg.get("billing_ttl_s") or 60))
    except (TypeError, ValueError):
        cfg["billing_ttl_s"] = 60
    if not isinstance(cfg.get("header"), list):
        cfg["header"] = list(DEFAULTS["header"])
    if not isinstance(cfg.get("labels"), dict):
        cfg["labels"] = dict(DEFAULTS["labels"])
    cfg["show_unknown_usage"] = bool(cfg.get("show_unknown_usage"))
    cfg["grok_billing"] = bool(cfg.get("grok_billing"))
    cfg["context_tokens"] = bool(cfg.get("context_tokens"))
    return cfg


def read_stdin() -> dict:
    try:
        raw = sys.stdin.read()
    except OSError:
        return {}
    if not raw.strip():
        return {}
    try:
        data = json.loads(raw)
    except json.JSONDecodeError:
        return {}
    return data if isinstance(data, dict) else {}


def detect(payload: dict) -> str:
    forced = (os.environ.get("STATUSBAR_10K_HARNESS") or "").strip().lower()
    if forced in ("grok", "claude", "antigravity", "generic"):
        return forced
    quota = payload.get("quota")
    if isinstance(quota, dict):
        for entry in quota.values():
            if isinstance(entry, dict) and "remaining_fraction" in entry:
                return "antigravity"
    if "schema_version" in payload or payload.get("trigger") in ("state", "refresh_interval"):
        return "grok"
    if isinstance(payload.get("rate_limits"), dict):
        return "claude"
    return "generic"


def parse_reset(value) -> dt.datetime | None:
    if value is None or isinstance(value, bool):
        return None
    if isinstance(value, (int, float)):
        try:
            number = float(value)
        except (TypeError, ValueError):
            return None
        if number < 1_000_000_000:
            number = dt.datetime.now(dt.timezone.utc).timestamp() + number
        try:
            return dt.datetime.fromtimestamp(number, dt.timezone.utc)
        except (OverflowError, OSError, ValueError):
            return None
    if isinstance(value, str):
        text = value.strip()
        if not text:
            return None
        try:
            return parse_reset(float(text))
        except ValueError:
            pass
        try:
            parsed = dt.datetime.fromisoformat(text.replace("Z", "+00:00"))
        except ValueError:
            return None
        if parsed.tzinfo is None:
            parsed = parsed.replace(tzinfo=dt.timezone.utc)
        return parsed
    return None


def reset_value(entry: dict) -> object:
    if "resets_at" in entry:
        return entry.get("resets_at")
    if "reset_time" in entry:
        return entry.get("reset_time")
    return entry.get("reset_in_seconds")


def window_from_rate(key: str, entry: dict) -> dict | None:
    if not isinstance(entry, dict) or "used_percentage" not in entry:
        return None
    try:
        used = float(entry["used_percentage"])
    except (TypeError, ValueError):
        return None
    return {"key": str(key), "used": used, "reset": reset_value(entry)}


def window_from_quota(key: str, entry: dict) -> dict | None:
    if not isinstance(entry, dict) or "remaining_fraction" not in entry:
        return None
    try:
        remaining = float(entry["remaining_fraction"])
    except (TypeError, ValueError):
        return None
    if remaining < 0 or remaining > 1:
        return None
    return {"key": str(key), "used": (1.0 - remaining) * 100.0, "reset": reset_value(entry)}


def windows_from_payload(payload: dict) -> list[dict]:
    found: list[dict] = []
    quota = payload.get("quota")
    if isinstance(quota, dict):
        for key, entry in quota.items():
            window = window_from_quota(str(key), entry)
            if window:
                found.append(window)
    limits = payload.get("rate_limits")
    if isinstance(limits, dict):
        for key, entry in limits.items():
            window = window_from_rate(str(key), entry)
            if window:
                found.append(window)
    return found


def sort_windows(windows: list[dict]) -> list[dict]:
    return sorted(windows, key=lambda item: (WINDOW_PRIORITY.get(item["key"], 100), item["key"]))


def label_windows(windows: list[dict], labels_map: dict) -> list[dict]:
    raw_labels = []
    for item in windows:
        mapped = labels_map.get(item["key"])
        raw_labels.append(str(mapped) if mapped else item["key"][:16])
    counts: dict[str, int] = {}
    for label in raw_labels:
        counts[label] = counts.get(label, 0) + 1
    seen: dict[str, int] = {}
    labeled = []
    for item, label in zip(windows, raw_labels):
        if counts[label] > 1:
            seen[label] = seen.get(label, 0) + 1
            shown = label if seen[label] == 1 else f"{label}·{item['key'][:12]}"
        else:
            shown = label
        labeled.append({**item, "label": shown})
    return labeled


def cache_file(identity: str) -> Path:
    safe = re.sub(r"[^a-z0-9_-]", "", identity) or "generic"
    return cache_dir() / f"{safe}.json"


def load_cached_windows(identity: str) -> list[dict]:
    path = cache_file(identity)
    try:
        cached = json.loads(path.read_text())
    except (OSError, json.JSONDecodeError):
        return []
    if not isinstance(cached, dict):
        return []
    raw = cached.get("windows")
    if not isinstance(raw, list):
        return []
    now = dt.datetime.now(dt.timezone.utc)
    fresh = []
    for item in raw:
        if not isinstance(item, dict) or "key" not in item or "used" not in item:
            continue
        end = parse_reset(item.get("reset"))
        if end is not None and end <= now:
            continue
        try:
            used = float(item["used"])
        except (TypeError, ValueError):
            continue
        fresh.append({"key": str(item["key"]), "used": used, "reset": item.get("reset")})
    return fresh


def save_cached_windows(identity: str, windows: list[dict]) -> None:
    directory = cache_dir()
    try:
        directory.mkdir(parents=True, exist_ok=True)
    except OSError:
        return
    payload = {
        "fetched_at": dt.datetime.now(dt.timezone.utc).timestamp(),
        "windows": [{"key": w["key"], "used": w["used"], "reset": w.get("reset")} for w in windows],
    }
    target = cache_file(identity)
    tmp = target.with_suffix(f".json.{os.getpid()}.tmp")
    try:
        fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
        with os.fdopen(fd, "w") as handle:
            json.dump(payload, handle, separators=(",", ":"))
        os.replace(tmp, target)
    except OSError:
        try:
            tmp.unlink(missing_ok=True)
        except OSError:
            pass


def cache_age_s(identity: str) -> float | None:
    path = cache_file(identity)
    try:
        cached = json.loads(path.read_text())
        fetched = float(cached["fetched_at"])
    except (OSError, json.JSONDecodeError, KeyError, TypeError, ValueError):
        return None
    return dt.datetime.now(dt.timezone.utc).timestamp() - fetched


def grok_auth_file() -> Path:
    home = Path(os.environ.get("GROK_HOME") or (Path.home() / ".grok"))
    return home / "auth.json"


def load_grok_token() -> str | None:
    try:
        data = json.loads(grok_auth_file().read_text())
    except (OSError, json.JSONDecodeError):
        return None
    if not isinstance(data, dict) or not data:
        return None
    entry = next(iter(data.values()), None)
    if not isinstance(entry, dict):
        return None
    key = entry.get("key")
    return key if isinstance(key, str) and key else None


def debug(message: str) -> None:
    if os.environ.get("STATUSBAR_10K_DEBUG") == "1":
        sys.stderr.write(message.rstrip() + "\n")


def fetch_grok_billing() -> list[dict]:
    token = load_grok_token()
    if not token:
        return []
    req = urllib.request.Request(
        BILLING_URL,
        headers={"Authorization": "Bearer " + token, "Accept": "application/json"},
    )
    try:
        with urllib.request.urlopen(req, timeout=FETCH_TIMEOUT_S) as resp:
            data = json.load(resp)
    except (urllib.error.URLError, urllib.error.HTTPError, TimeoutError, json.JSONDecodeError, OSError) as exc:
        debug(f"billing fetch failed: {exc.__class__.__name__}")
        return []
    cfg = data.get("config", data) if isinstance(data, dict) else {}
    if not isinstance(cfg, dict):
        return []
    period = cfg.get("currentPeriod") if isinstance(cfg.get("currentPeriod"), dict) else {}
    used = cfg.get("creditUsagePercent")
    end = period.get("end") or cfg.get("billingPeriodEnd")
    if used is None or not end:
        return []
    try:
        used_f = float(used)
    except (TypeError, ValueError):
        return []
    ptype = str(period.get("type") or "")
    ptype = ptype.replace("USAGE_PERIOD_TYPE_", "") or "WEEKLY"
    return [{"key": "billing", "used": used_f, "reset": str(end), "period": ptype}]


def maybe_grok_billing(identity: str, payload: dict, have_windows: bool, cfg: dict) -> list[dict]:
    if identity != "grok" or not cfg.get("grok_billing") or have_windows:
        return []
    cached = load_cached_windows(identity)
    age = cache_age_s(identity)
    fresh_enough = age is not None and 0 <= age < cfg["billing_ttl_s"] and bool(cached)
    trigger = payload.get("trigger")
    if fresh_enough or (trigger == "state" and cached):
        return cached
    fetched = fetch_grok_billing()
    if fetched:
        save_cached_windows(identity, fetched)
        return fetched
    return cached


def merge_windows(cached: list[dict], fresh: list[dict]) -> list[dict]:
    by_key = {item["key"]: item for item in cached}
    for item in fresh:
        by_key[item["key"]] = item
    return sort_windows(list(by_key.values()))


def usage_color(pct: float, cfg: dict) -> str:
    if pct >= cfg["thresholds"]["red"]:
        return RED
    if pct >= cfg["thresholds"]["amber"]:
        return YELLOW
    return GREEN


def fmt_pct(pct: float) -> str:
    if abs(pct - round(pct)) < 0.05:
        return f"{int(round(pct))}%"
    return f"{pct:.1f}%"


def fmt_tokens(count: float) -> str:
    if count >= 1_000_000:
        return f"{count / 1_000_000:.1f}M"
    if count >= 1000:
        scaled = count / 1000
        if scaled >= 100:
            return f"{int(round(scaled))}k"
        return f"{scaled:.1f}k"
    return str(int(count))


def fmt_countdown(seconds: float) -> str:
    total = int(seconds)
    if total <= 0:
        return "0:00:00"
    days, rem = divmod(total, 86400)
    hours, rem = divmod(rem, 3600)
    minutes, secs = divmod(rem, 60)
    if days:
        return f"{days}d {hours:02d}:{minutes:02d}:{secs:02d}"
    return f"{hours:02d}:{minutes:02d}:{secs:02d}"


def fmt_reset_local(end: dt.datetime, cfg: dict, long_form: bool) -> str:
    local = end.astimezone()
    clock = local.strftime("%H:%M")
    if not long_form or cfg.get("weekdays") == "off":
        return clock
    names = WEEKDAYS_PL if cfg.get("weekdays") == "pl" else WEEKDAYS_EN
    return f"{names[local.weekday()]} {clock}"


def current_dir(payload: dict) -> str:
    workspace = payload.get("workspace")
    if isinstance(workspace, dict) and workspace.get("current_dir"):
        return str(workspace["current_dir"])
    if payload.get("cwd"):
        return str(payload["cwd"])
    return os.getcwd()


def build_prefix(payload: dict) -> str:
    try:
        user = os.environ.get("USER") or os.environ.get("LOGNAME") or Path.home().name
    except OSError:
        user = "?"
    try:
        host = os.uname().nodename.split(".")[0]
    except AttributeError:
        host = "?"
    dirname = Path(current_dir(payload)).name or "/"
    return f"{DIM}[{user}@{host} {RESET}{BOLD}{dirname}{RESET}{DIM}]{RESET}"


def build_model(payload: dict) -> str | None:
    model = payload.get("model")
    name = None
    if isinstance(model, dict):
        name = model.get("display_name") or model.get("id")
    elif isinstance(model, str) and model:
        name = model
    if not name:
        name = payload.get("modelName")
    if not name:
        return None
    return f"{ACCENT}{BOLD}{name}{RESET}"


def build_context(payload: dict, cfg: dict) -> str | None:
    ctx = payload.get("context_window")
    if not isinstance(ctx, dict) or "used_percentage" not in ctx:
        return None
    try:
        pct = float(ctx["used_percentage"])
    except (TypeError, ValueError):
        return None
    color = usage_color(pct, cfg)
    text = f"{DIM}ctx{RESET} {color}{BOLD}{fmt_pct(pct)}{RESET}"
    if cfg.get("context_tokens"):
        try:
            used = float(ctx["context_tokens"])
            size = float(ctx["context_window_size"])
        except (KeyError, TypeError, ValueError):
            used = size = None
        if used is not None and size:
            text += f" {DIM}({fmt_tokens(used)}/{fmt_tokens(size)}){RESET}"
    return text


def build_path(payload: dict) -> str:
    path = current_dir(payload)
    columns = os.environ.get("COLUMNS")
    try:
        width = int(columns) if columns else 0
    except ValueError:
        width = 0
    limit = max(12, min(48, width // 2)) if width else 48
    if len(path) > limit:
        path = "…" + path[-(limit - 1) :]
    return f"{DIM}{path}{RESET}"


def build_branch(payload: dict) -> str | None:
    workspace = payload.get("workspace")
    if not isinstance(workspace, dict) or not workspace.get("branch"):
        return None
    return f"{GREEN}{workspace['branch']}{RESET}"


def build_cost(payload: dict) -> str | None:
    cost = payload.get("cost")
    if not isinstance(cost, dict) or "total_cost_usd" not in cost:
        return None
    try:
        amount = float(cost["total_cost_usd"])
    except (TypeError, ValueError):
        return None
    if amount < 0.005:
        return None
    return f"{DIM}${amount:.2f}{RESET}"


def build_effort(payload: dict) -> str | None:
    effort = payload.get("effort")
    if not isinstance(effort, dict) or not effort.get("level"):
        return None
    return f"{DIM}{effort['level']}{RESET}"


HEADER_BUILDERS = {
    "prefix": lambda payload, cfg: build_prefix(payload),
    "path": lambda payload, cfg: build_path(payload),
    "model": lambda payload, cfg: build_model(payload),
    "context": lambda payload, cfg: build_context(payload, cfg),
    "branch": lambda payload, cfg: build_branch(payload),
    "cost": lambda payload, cfg: build_cost(payload),
    "effort": lambda payload, cfg: build_effort(payload),
}


def render_window(item: dict, cfg: dict) -> str:
    pct = float(item["used"])
    color = usage_color(pct, cfg)
    head = f"{DIM}{item['label']}{RESET} {color}{BOLD}{fmt_pct(pct)} / 100%{RESET}"
    end = parse_reset(item.get("reset"))
    if end is None:
        return f"{head}  {DIM}resets unknown{RESET}"
    remain = (end - dt.datetime.now(dt.timezone.utc)).total_seconds()
    long_form = remain >= 86400 or item["key"] in ("seven_day", "seven_day_opus", "seven_day_sonnet", "billing")
    clock = fmt_reset_local(end, cfg, long_form)
    timer = fmt_countdown(remain)
    return f"{head}  {DIM}resets {clock}{RESET}  {CYAN}{BOLD}{timer}{RESET}"


def header_line(payload: dict, cfg: dict) -> str:
    sep = f"  {DIM}│{RESET}  "
    parts = []
    for name in cfg["header"]:
        builder = HEADER_BUILDERS.get(str(name))
        if builder is None:
            continue
        part = builder(payload, cfg)
        if part:
            parts.append(part)
    return sep.join(parts) if parts else f"{DIM}?{RESET}"


def unknown_line() -> str:
    return f"  {DIM}└─ usage — / 100%  resets unknown{RESET}"


def tree_lines(payload: dict, windows: list[dict], cfg: dict) -> list[str]:
    lines = [header_line(payload, cfg)]
    if not windows:
        if cfg.get("show_unknown_usage"):
            lines.append(unknown_line())
        return lines
    last = len(windows) - 1
    for index, item in enumerate(windows):
        glyph = "└─" if index == last else "├─"
        lines.append(f"  {DIM}{glyph}{RESET} {render_window(item, cfg)}")
    return lines


def row_line(payload: dict, windows: list[dict], cfg: dict) -> str:
    sep = f"  {DIM}│{RESET}  "
    parts = [header_line(payload, cfg)]
    if not windows:
        if cfg.get("show_unknown_usage"):
            parts.append(f"{DIM}usage — / 100%  resets unknown{RESET}")
    else:
        parts.extend(render_window(item, cfg) for item in windows)
    return sep.join(part for part in parts if part)


def fit_columns(line: str) -> bool:
    raw = os.environ.get("COLUMNS")
    if not raw:
        return False
    try:
        width = int(raw)
    except ValueError:
        return False
    return len(strip_ansi(line)) <= width


def cap_lines(lines: list[str], max_lines: int) -> list[str]:
    if len(lines) <= max_lines:
        return lines
    if max_lines <= 1:
        return lines[:1]
    kept = lines[: max_lines - 1]
    extra = len(lines) - (max_lines - 1)
    kept.append(f"  {DIM}└─ +{extra} more{RESET}")
    return kept


def render(payload: dict, windows: list[dict], cfg: dict) -> str:
    layout = cfg["layout"]
    if layout == "auto":
        row = row_line(payload, windows, cfg)
        layout = "row" if fit_columns(row) else "tree"
        if layout == "row":
            lines = [row]
        else:
            lines = tree_lines(payload, windows, cfg)
    elif layout == "row":
        lines = [row_line(payload, windows, cfg)]
    else:
        lines = tree_lines(payload, windows, cfg)
    lines = cap_lines(lines, cfg["max_lines"])
    return "\n".join(lines)


def resolve_windows(payload: dict, cfg: dict) -> tuple[str, list[dict]]:
    identity = detect(payload)
    fresh = windows_from_payload(payload)
    if fresh:
        merged = merge_windows(load_cached_windows(identity), fresh)
        save_cached_windows(identity, merged)
        windows = merged
    else:
        windows = maybe_grok_billing(identity, payload, False, cfg)
        if not windows:
            windows = load_cached_windows(identity)
    windows = label_windows(sort_windows(windows), cfg.get("labels") or {})
    return identity, windows


def paint(payload: dict, cfg: dict | None = None) -> str:
    cfg = cfg or load_config()
    _identity, windows = resolve_windows(payload, cfg)
    return render(payload, windows, cfg)


def init_config() -> int:
    path = user_config_path()
    if path.is_file() and not os.environ.get("STATUSBAR_10K_CONFIG"):
        sys.stderr.write(f"refusing to overwrite {path}\n")
        return 1
    if os.environ.get("STATUSBAR_10K_CONFIG") and path.is_file():
        sys.stderr.write(f"refusing to overwrite {path}\n")
        return 1
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(DEFAULTS, indent=2) + "\n")
    sys.stdout.write(str(path) + "\n")
    return 0


def demo() -> int:
    cfg = load_config()
    cfg["grok_billing"] = False
    samples = [
        ("grok", {"schema_version": 1, "trigger": "state", "workspace": {"current_dir": "/tmp/demo"}, "model": {"display_name": "Grok 4.6"}, "context_window": {"used_percentage": 25, "context_tokens": 24100, "context_window_size": 200000}}),
        ("claude", {"workspace": {"current_dir": "/tmp/demo"}, "model": {"display_name": "Opus"}, "rate_limits": {"five_hour": {"used_percentage": 35, "reset_in_seconds": 3600}, "seven_day": {"used_percentage": 91, "reset_in_seconds": 200000}}}),
        ("antigravity", {"workspace": {"current_dir": "/home/user/projects/demo-app"}, "model": {"display_name": "Claude Opus 4.6 (Thinking)"}, "quota": {"api_key_default": {"remaining_fraction": 0.65, "reset_in_seconds": 90061}, "3p-weekly": {"remaining_fraction": 0.399, "reset_in_seconds": 500000}}}),
    ]
    blocks = []
    for name, payload in samples:
        os.environ["STATUSBAR_10K_HARNESS"] = name if name != "antigravity" else ""
        # detection should not need the env for these three
        os.environ.pop("STATUSBAR_10K_HARNESS", None)
        blocks.append(f"# {name} → {detect(payload)}\n{render(payload, label_windows(sort_windows(windows_from_payload(payload)), cfg['labels']), cfg)}")
    sys.stdout.write("\n\n".join(blocks) + "\n")
    return 0


def self_test() -> int:
    failures = []
    passed = 0

    def check(name: str, ok: bool, detail: str = "") -> None:
        nonlocal passed
        if ok:
            passed += 1
        else:
            failures.append(f"{name}: {detail}")

    cfg = json.loads(json.dumps(DEFAULTS))
    now = dt.datetime.now(dt.timezone.utc)
    soon = (now + dt.timedelta(seconds=90061)).timestamp()
    later = (now + dt.timedelta(seconds=500000)).timestamp()

    quota_payload = {
        "workspace": {"current_dir": "/home/user/projects/demo-app"},
        "model": {"display_name": "Claude Opus 4.6 (Thinking)"},
        "quota": {
            "api_key_default": {"remaining_fraction": 0.65, "reset_time": soon},
            "3p-weekly": {"remaining_fraction": 0.399, "reset_time": later},
        },
    }
    check("agy identity", detect(quota_payload) == "antigravity", detect(quota_payload))
    agy = strip_ansi(render(quota_payload, label_windows(sort_windows(windows_from_payload(quota_payload)), cfg["labels"]), cfg))
    check("agy used 35", "quota 35% / 100%" in agy, agy)
    check("agy used 60.1", "3p-weekly 60.1% / 100%" in agy, agy)
    check("agy tree", "├─" in agy and "└─" in agy, agy)
    check("agy dir", "demo-app" in agy, agy)
    check("agy model", "Claude Opus 4.6 (Thinking)" in agy, agy)
    check("agy countdown", "1d 01:01:0" in agy, agy)
    check("agy weekday", any(day in agy for day in WEEKDAYS_PL), agy)

    claude_payload = {
        "cwd": "/tmp/demo",
        "model": "Opus",
        "rate_limits": {
            "five_hour": {"used_percentage": 35, "reset_in_seconds": 90},
            "seven_day": {"used_percentage": 91, "resets_at": later},
            "seven_day_opus": {"used_percentage": 10, "resets_at": later},
        },
    }
    check("claude identity", detect(claude_payload) == "claude")
    claude = strip_ansi(render(claude_payload, label_windows(sort_windows(windows_from_payload(claude_payload)), cfg["labels"]), cfg))
    check("claude labels", "5h 35% / 100%" in claude and "7d 91% / 100%" in claude and "7d opus 10% / 100%" in claude, claude)
    check("claude red path present", "91%" in claude)

    grok_payload = {
        "schema_version": 1,
        "trigger": "state",
        "model": {"display_name": "Grok 4.6"},
        "workspace": {"current_dir": "/tmp/demo", "branch": "main"},
        "context_window": {"used_percentage": 25, "context_tokens": 24100, "context_window_size": 200000},
        "effort": {"level": "xhigh"},
    }
    check("grok identity", detect(grok_payload) == "grok")
    grok_cfg = json.loads(json.dumps(cfg))
    grok_cfg["header"] = ["prefix", "model", "context", "branch", "effort"]
    grok = strip_ansi(render(grok_payload, [], grok_cfg))
    check("grok context", "ctx 25% (24.1k/200k)" in grok, grok)
    check("grok branch", "main" in grok and "xhigh" in grok, grok)
    check("grok no fake usage", "0% / 100%" not in grok, grok)

    # quota wins over a grok-like trigger if both ever appear
    both = dict(quota_payload)
    both["schema_version"] = 1
    check("quota before schema", detect(both) == "antigravity")

    bad_fraction = {"quota": {"x": {"remaining_fraction": 2}}}
    check("reject bad fraction", windows_from_payload(bad_fraction) == [])

    row_cfg = json.loads(json.dumps(cfg))
    row_cfg["layout"] = "row"
    row = render(claude_payload, label_windows(sort_windows(windows_from_payload(claude_payload)), cfg["labels"]), row_cfg)
    check("row is one line", row.count("\n") == 0, row)

    cap_cfg = json.loads(json.dumps(cfg))
    cap_cfg["max_lines"] = 3
    capped = strip_ansi(render(claude_payload, label_windows(sort_windows(windows_from_payload(claude_payload)), cfg["labels"]), cap_cfg))
    check("cap", capped.endswith("+2 more") and capped.count("\n") == 2, capped)

    # collision: two keys explicitly labeled the same
    collide_cfg = json.loads(json.dumps(cfg))
    collide_cfg["labels"]["3p-weekly"] = "quota"
    collided = strip_ansi(render(quota_payload, label_windows(sort_windows(windows_from_payload(quota_payload)), collide_cfg["labels"]), collide_cfg))
    check("label collision", "quota·" in collided, collided)

    # billing is not attempted for claude, and a state-triggered grok with a warm
    # cache does not need auth. Use a private cache dir.
    tmp = tempfile.mkdtemp(prefix="statusbar-10k-")
    os.environ["STATUSBAR_10K_CACHE_DIR"] = tmp
    os.environ["GROK_HOME"] = tmp
    os.environ.pop("STATUSBAR_10K_HARNESS", None)
    save_cached_windows("grok", [{"key": "billing", "used": 41, "reset": later}])
    painted = strip_ansi(paint(grok_payload, cfg))
    check("cached allowance", "allowance 41% / 100%" in painted, painted)
    check("no auth read", not (Path(tmp) / "auth.json").exists())

    empty = strip_ansi(render({}, [], cfg))
    check("empty still prints", "usage — / 100%" in empty, empty)

    if failures:
        sys.stderr.write("\n".join(failures) + "\n")
        return 1
    sys.stdout.write(f"ok {passed} checks\n")
    return 0


def main() -> int:
    args = sys.argv[1:]
    if "--self-test" in args:
        return self_test()
    if "--init" in args:
        return init_config()
    if "--demo" in args:
        return demo()
    dump_path = None
    if "--dump" in args:
        index = args.index("--dump")
        if index + 1 >= len(args):
            sys.stderr.write("usage: statusbar.py --dump PATH\n")
            return 2
        dump_path = Path(args[index + 1]).expanduser()
    try:
        sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    except (AttributeError, OSError):
        pass
    payload = read_stdin()
    if dump_path is not None:
        try:
            dump_path.parent.mkdir(parents=True, exist_ok=True)
            fd = os.open(dump_path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
            with os.fdopen(fd, "w") as handle:
                json.dump(payload, handle)
        except OSError as exc:
            debug(f"dump failed: {exc}")
    sys.stdout.write(paint(payload) + "\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
