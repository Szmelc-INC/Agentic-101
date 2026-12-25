# agents

How to run AI agents (and swarms of them) without wasting allowance or losing work.

| Doc | What |
|---|---|
| [orchestration.md](orchestration.md) | Standing authorization, budget formula, tiers, hard stops, effort/model, spawn vs inline, briefs |
| [session-files.md](session-files.md) | GOALS / TASKS / logs layout, one-writer rule, atomic writes, resume procedure |
| [templates/GOALS.md](templates/GOALS.md) | Persistent per-project goals (close-ended + open-ended) |
| [templates/TASKS.md](templates/TASKS.md) | Session board: budget line + task table |
| [templates/brief.md](templates/brief.md) | What every sub-agent brief must contain |

Core idea: files are memory, contexts are disposable caches. Plan as a DAG, freeze contracts first, ship a thin
end-to-end path, then polish.
