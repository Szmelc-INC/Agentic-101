# zcode: drive the ZCode agent CLI headless

`agentic zcode` talks to `zcode app-server` (the ZCode desktop app's agent CLI, v0.18.0 bundled in ZCode 4.0.0)
over its NDJSON stdio protocol, so scripts and swarms can send a prompt to a GLM model and get one JSON result
with a token meter. Protocol facts below were read from the CLI bundle and checked live with read-only calls
(2026-12-25); a full prompt turn was tested against an in-process fake server only (see Known gaps).

## Commands

| Command | What it does | Cost |
|---|---|---|
| `zcode run [prompt...]` | new session in `--cwd`, send the prompt (args, or stdin when none or `-`), wait for the turn to end, print the response or the result JSON (`--json`) | model quota; adds one session to ZCode history |
| `zcode usage <session-id>` | `session/usage` token meter of any stored session; an unknown id is an error (exit 1) | none |
| `zcode sessions [--limit N]` | `session/list`, newest first (default 20, `0` = all) | none |

`run` flags:

| Flag | Default | Meaning |
|---|---|---|
| `--model` | `account:zai-individual-coding-plan/GLM-5.3` | `providerId/modelId`, split at the first `/`; sent at create and on send |
| `--mode` | `guarded` | `guarded`, `plan`, `build`, `edit`, `auto`, `yolo` (the bare CLI's `-p` default is `yolo`) |
| `--cwd` | `.` | session workspace (absolute path = `workspacePath` = `workspaceKey`) |
| `--timeout` | `10m` | then `session/stop`, `result_type: cancelled`, exit 1 |
| `--allow-tool` | none | tool names whose permission requests are allowed; `*` = all |
| `--deny-tool` | none | `toolDenylist` on send: the model never sees these tools |
| `--api-key-env` | `ZCODE_API_KEY` | env var whose value answers the server's auth-header request (see Auth) |
| `--thought-level` | none | `thoughtLevel` at create (model dependent; unsupported values are skipped by the server) |
| `--stream` | off | text deltas and scheduled tools to stderr while the turn runs |

Group flag `--zcode-bin` (else `$ZCODE_BIN`, else `zcode` on PATH): a command that accepts `app-server` and runs
the bundled `zcode.cjs` (the CLI needs `ZCODE_BUILTIN_PROVIDER_CONFIG_FILE` pointing at the bundled
`resources/config/provider/zcode-builtin.json`; a wrapper script is the easy way). Exit code 1 on any failure,
including a turn whose `result_type` is not `success`; `--json` still prints the result first.

## Result JSON (`run --json`)

```json
{
  "ok": true,
  "session_id": "sess_<uuid>",
  "provider": "account:zai-individual-coding-plan",
  "model": "GLM-5.3",
  "mode": "guarded",
  "workspace": "/abs/dir",
  "response": "final assistant text",
  "result_type": "success",
  "error": {"stage": "start|create|subscribe|send|turn|timeout|interrupted", "code": -32031, "type": "", "message": ""},
  "tool_calls": 2,
  "permission_denials": [{"tool": "Bash", "risk": "high"}],
  "duration_ms": 1500,
  "turn_tokens": 42,
  "turn_usage": {},
  "usage": {"total_tokens": 0, "input_tokens": 0, "output_tokens": 0, "reasoning_tokens": 0,
            "cache_creation_tokens": 0, "cache_read_tokens": 0, "model_requests": 0, "model_errors": 0},
  "events": 17
}
```

`error` only on failure (`code` = JSON-RPC code when the server returned one). `result_type` is the server's
(`success`, `cancelled`, `error_max_turns`, `error_max_budget`, `error_during_execution`, `error_max_tool_calls`)
or `failed` (a `turn.failed` event) / `cancelled` (timeout or Ctrl-C). `turn_tokens` and `turn_usage` come from the
`turn.completed` event; `usage` is `session/usage` read after it (sqlite totals of the whole session, may lag
the event slightly). The API key is never part of the result or of any message.

## Protocol (zcode CLI 0.18.0)

One JSON object per line, no `jsonrpc` key. The shape says what a frame is:

| Shape | Meaning |
|---|---|
| `{id, method, params}` from client | request; answered by `{id, result}` or `{id, error:{code,message,data}}` |
| `{method, params}` from server | notification (`session/event`, `state.updated`, `startup/storageState`, ...) |
| `{id, method, params}` from server | server request: the client must answer, echoing the id verbatim (ids may collide with the client's own) |

Param schemas are strict (an unknown key = -32602). The run flow:

1. `session/create {sessionId: "sess_<uuid>", workspace: {workspacePath, workspaceKey}, mode, model: {providerId, modelId}, persistence: "deferred", thoughtLevel?}`. `deferred` = the session is stored only once a prompt is accepted.
2. `session/subscribe {sessionId, deliveryKind: "desktop-continuous"}`; events flow only after this.
3. `session/send {sessionId, content, modelSelection: {providerId, modelId}, inputId, toolDenylist?}` returns `{accepted, sessionId, stateRevision}` at once. The model selection is a top-level send param (the server builds its internal intent from it); without it and without a configured default the CLI fails with "Select a model before sending a message".
4. `session/event` notifications `{eventId, sessionId, turnId?, seq, timestamp, type, payload}`. Types include `turn.started`, `part.delta {messageId, partId, field, delta}`, `tool.updated {kind, toolName, ...}`, `permission.requested`, `turn.completed {response, tokenCount, usage, toolCallCount, duration, inputId, resultType}` and `turn.failed {error:{type,message,code}, turnPhase, inputId}`. The driver ends on the completed/failed event of its own `inputId` and session (child and other sessions are ignored).
5. `session/usage {sessionId}`, then `session/close {sessionId}`; on timeout or Ctrl-C `session/stop {sessionId}` first. Then stdin EOF; after 5 s the server's process group is killed.

Server requests the driver answers:

| Method | Answer |
|---|---|
| `interaction/requestPermission {toolName, riskLevel, reason, input, options, ...}` | `{decision: "allow"}` for `--allow-tool` names, else `{decision: "deny", reason}` (recorded in `permission_denials`) |
| `interaction/requestProviderRuntimeHeaders {modelSelection, providerId, accountAccess?, ...}` | `{headersApplied: true, requestAuth: {apiKey}}` when the `--api-key-env` variable is set, else `{headersApplied: false, errorMessage}` |
| anything else (`session/requestRuntimePreferences`, `session/readReplyLanguage`, `interaction/requestUserInput`, credential cipher, browser, ...) | error -32601; the server falls back to its defaults for preferences and reply language |

`session/usage` answers all zeros for an id it does not know. `zcode usage` therefore checks an empty meter with
`session/subagents {sessionId}` (read-only; -32004 "Session not found" for an unknown id). `session/list` returns
50 sessions unless `limit` is sent.

## Auth: why a run needs a key

`zcode app-server` builds its provider registry in host mode: before every model request it asks its client
(normally the desktop GUI, which holds the account login) for auth headers, and if the client does not apply
them the request fails with -32031 "Provider runtime headers were not applied before model request attempt".
The standalone `zcode -p` path instead reads the CLI's own credential store, filled by `zcode login`.
So a headless run needs one of:

- an API key in the `--api-key-env` variable, passed back as `requestAuth.apiKey` (a field of the server's
  answer schema; which provider types honour it is unverified, see Known gaps), or
- `zcode login` plus the plain CLI (`zcode -p`), which this driver does not use.

The driver never reads the desktop app's stored credentials.

Account providers (`account:*`, the default `--model`) are a second hurdle (code reading, unverified live): in
host mode the server's account source starts empty and is filled only when the client pushes it with
`provider/updateAccountConfig`, which the desktop app does from its login. A headless server therefore likely
sees no entitled account provider and may reject the default model before it ever asks for headers. An API-key
provider (`zai-api`, `bigmodel-api`) plus `--api-key-env` is the more plausible headless path.

## Known gaps

- No live prompt turn has been run yet: the full flow is tested against a fake server built from the extracted
  schemas, the read-only calls (`sessions`, `usage`) against the real server.
- `requestAuth.apiKey` for `account:zai-individual-coding-plan` is unverified; the account path may expect a
  project token or headers instead of a raw key.
- Model ids come from stored sessions (GLM-5.3, GLM-5.3-Flash, GLM-5.4 on the coding plan); there is no
  model-list call without creating a session.
- `account:*` providers likely need the desktop app's `provider/updateAccountConfig` push (see Auth); the
  default `--model` may fail headless. Model ids of the API-key providers are not yet known.
- `interaction/requestUserInput` (model questions, MCP elicitation) is refused; the turn continues without it.
- The coding plan's remaining quota cannot be read from Z.ai; `agentic army` estimates it from the local request
  log (provider `zai`, see [agentic-army.md](agentic-army.md)).
