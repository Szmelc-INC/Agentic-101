# ARMY: provider limits, ledger, queue, health

`agentic army` is one view over every provider: live limits, the last known limits (ledger), the task queue
derived from session boards, and health. Everything is scriptable with `--json`.

## Commands

| Command | What it does |
|---|---|
| `army status [-p name,...]` | probes providers (in parallel, 30 s overall), updates the ledger, prints the table and `queue: N waiting  running: M  last error: ...` |
| `army watch [--every 60s]` | same in a loop (min 5 s); redraws on a TTY, one JSON object per line with `--json`; Ctrl-C exits |
| `army limits [-p name]` | ledger (last measured windows) plus the built-in documented limits; never probes |
| `army queue` | waiting / running / gated tasks from `<root>/.sessions/*/TASKS.md` |
| `army health [--probe]` | per-provider state, last error, ledger age |
| `provider list` | registered providers, kind, whether their key env var is set (never its value), last known state |
| `provider probe [name...]` | probe now (all when no name), update the ledger, detailed view |
| `provider limits <name>` | ledger and documented limits of one provider |

## Providers, env vars and what a probe costs

| Provider | Kind | Key env | Probe request | Cost |
|---|---|---|---|---|
| `claude` | subscription | none (claude-budget chain) | oauth usage endpoint, cached | no tokens |
| `ollama` | local | none; `OLLAMA_HOST` (default `http://127.0.0.1:11434`) | `GET /api/tags`, `GET /api/ps` | none; refused connection = state `down`, no error |
| `groq` | api | `GROQ_API_KEY` | `GET /openai/v1/models` | no generation tokens |
| `gemini` | api | `GEMINI_API_KEY` or `GOOGLE_API_KEY` | `GET /v1beta/models?pageSize=1` (key in the `x-goog-api-key` header) | no generation tokens |
| `openrouter` | api | `OPENROUTER_API_KEY` | `GET /api/v1/key` | free; returns the free-model daily counter and key credit limit |
| `zai` | subscription | none; `ZAI_PLAN` = `lite` (default), `pro`, `max` | reads ZCode's request log `~/.zcode/cli/db/db.sqlite` with `sqlite3 -readonly` | none, no network |

A missing key gives state `unknown` with summary `no key ($VAR)` and no error. Keys are never printed, stored in
the ledger or included in error text; error bodies are cut to 200 characters; 429 = state `limited` with the reset
from `Retry-After` (Gemini: the `retryDelay` and `quotaId` in the 429 body details).

Where limit numbers come from (`origin` per window):

- `measured`: read from the provider (openrouter counters, `x-ratelimit-*` headers, 429 details).
- `estimated`: computed from a local log (`zai`), so usage from elsewhere is missing.
- `documented`: built-in table, no usage percentage. Groq documents `x-ratelimit-*` headers
  (requests per day, tokens per minute) but the models endpoint did not return them in a live check, so Groq
  shows documented windows unless the headers appear. Gemini documents no rate-limit headers; its free-tier
  quotas are per model bucket and change, so see AI Studio.

### Z.ai GLM coding plan (`zai`)

Z.ai documents no quota endpoint, so the probe adds up credits with the
[published formula](https://docs.z.ai/devpack/overview) (read 2026-12-26):

| Plan | 5 h credits | 7 d credits |
|---|---|---|
| lite | 2,000 | 10,000 |
| pro | 12,000 | 60,000 |
| max | 28,000 | 140,000 |

`credits = (fresh input x I + cached input x C + output x O) / 10,000`, with I / C / O = 4.6 / 1.1 / 16 (GLM-5.4),
6.9 / 1.7 / 24 (GLM-5.3), 2.3 / 0.56 / 8 (GLM-5.3-Flash, half until 2027-01-31). Outside peak hours (Mon-Fri
14:00-18:00 UTC+8) everything costs half. Unknown models count as GLM-5.3.

- 5 h window: opens with the first request after the previous one ended, or with a request served before the reset
  announced by a 1308 error (the quota was restored early, e.g. by a reset card). 7 d window: placed by the last weekly-limit
  error (1310) in the log, repeated every 7 days (wrong if the plan was bought anew since); with none, the last 7 days
  and no reset time.
- A limit error (1308 = 5 h, 1310 = weekly) whose reset is still ahead gives state `limited` with a `measured` window,
  unless a later request was served. From 90% the state is `lean`. An expired plan (1309) is `down`.
- Not counted: MCP tool calls (1.2 credits each), other machines and tools on the same plan, credit packs.

A new provider is one package with `provider.Register` in `init()` plus a blank import in
`internal/provider/all`. Optional methods `Documented() []provider.Window`, `Kind() string` and
`KeyEnv() []string` feed `army limits` and `provider list`.

## Queue rules

From every board under `<root>/.sessions` (`--root`, default git toplevel):

- waiting: status `todo` and every id in `deps` (comma/space separated, `-` = none) is `done` on the same board
- gated: `todo` with an unfinished or unknown dependency
- running: status `doing` and runner is not `main`

## Ledger

`$XDG_DATA_HOME/agentic/ledger.json` (default `~/.local/share/agentic/ledger.json`), rewritten atomically
(temp file in the same directory, then rename; last writer wins). Every live probe updates it.

```json
{"version": 1, "providers": {"groq": {
  "status": {"provider": "groq", "kind": "api", "state": "ok", "windows": [], "at": "..."},
  "measured": [{"name": "day", "used": 0.1, "origin": "measured"}], "measured_at": "...",
  "last_error": "rate limited (...)", "error_at": "...", "updated_at": "..."}}}
```

`status` is the last probe; `measured` (measured and estimated windows) is replaced only by a probe that has such windows, so the last known
numbers survive a later `down` or `no key` reading; `last_error` is replaced only by a newer error. A corrupt
ledger is moved to `ledger.json.bad` and rebuilt.
