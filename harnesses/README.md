# Harnesses

Agent CLIs (the "harness" around a model) and what this repo offers for each. State as of 2026-12.

| Harness | Vendor | In this repo | Notes |
|---|---|---|---|
| Claude Code | Anthropic | [claude-code/](claude-code): `ctp` (teleprompter CLI) and teleprompter mod, [centrala plugin](claude-code/plugins/centrala) (`hq` sessions), [statusbar-10k](claude-code/statusbar), budget hook (`claude-budget`) | Plugins/mods, hooks, sub-agents, worktree isolation, status line command |
| Codex CLI | OpenAI | planned | Headless `exec` mode; large fixed prompt overhead per call; plan allowance |
| Gemini CLI | Google | planned | Open source; free tier through a Google account or API key |
| opencode | community | planned | Open source, provider-agnostic TUI/CLI |
| Aider | community | planned | Git-native pair programming; works with many providers and local models |
| Grok Build | xAI | planned (status bar recipe only) | Runs a status command like Claude Code; see the statusbar-10k skill |
| Antigravity (`agy`) | Google | planned | Headless mode exists; separate quota from API keys |

Per-harness folder contract (so `agentic` can manage them later, see [docs/ROADMAP.md](../docs/ROADMAP.md)):

```
harnesses/<name>/
  README.md        install, config paths, what we ship
  plugins/ ...     add-ons in the harness's own format
  profile/         optional: config + rules + plugins bundle
```
