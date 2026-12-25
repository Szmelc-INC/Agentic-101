# centrala — Claude Code plugin

Companion plugin for the [`centrala`](../../../../docs/centrala.md) launcher (`hq`).

- **SessionStart hook** — inside a workspace, injects the mission, where it was launched from, and the
  settings the session already added (silent anywhere else, and a no-op when `centrala` isn't installed).
- **Skill `centrala`** — teaches the agent when and how to tune its own session with `centrala perm`
  (sticky `cd`, narrow allows, env), and to stop at guardrail refusals.
- **Commands** — `/centrala:perm …`, `/centrala:status`, `/centrala:done "outcome"`.

Install: `/plugin marketplace add Szmelc-INC/Agentic-101` → `/plugin install centrala@agentic-101`.
