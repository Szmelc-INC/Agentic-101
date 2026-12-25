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

A missing key gives state `unknown` with summary `no key ($VAR)` and no error. Keys are never printed, stored in
the ledger or included in error text; error bodies are cut to 200 characters; 429 = state `limited` with the reset
from `Retry-After` (Gemini: the `retryDelay` and `quotaId` in the 429 body details).

Where limit numbers come from (`origin` per window):

- `measured`: read from the provider (openrouter counters, `x-ratelimit-*` headers, 429 details).
- `documented`: built-in table, no usage percentage. Groq documents `x-ratelimit-*` headers
  (requests per day, tokens per minute) but the models endpoint did not return them in a live check, so Groq
  shows documented windows unless the headers appear. Gemini documents no rate-limit headers; its free-tier
  quotas are per model bucket and change, so see AI Studio.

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

`status` is the last probe; `measured` is replaced only by a probe that has measured windows, so the last known
numbers survive a later `down` or `no key` reading; `last_error` is replaced only by a newer error. A corrupt
ledger is moved to `ledger.json.bad` and rebuilt.
