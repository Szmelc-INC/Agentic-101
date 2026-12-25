---
description: Show this centrala workspace — mission, status, settings the session added, recent changes
allowed-tools: Bash(centrala *)
---

## Workspace
!`centrala show 2>&1 || echo "not inside a centrala workspace"`

## Settings changes
!`centrala perm log 2>&1 | tail -n 15`

Summarize the above in at most five lines: mission, status, what the session added to its settings.
