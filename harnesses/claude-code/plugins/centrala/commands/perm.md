---
description: Change this session's settings (working dirs, rules, env) via centrala perm — live, logged, undoable
argument-hint: add-dir PATH | allow RULE | deny RULE | env K=V | undo | log | show  [-r why]
allowed-tools: Bash(centrala perm *)
---

Run `centrala perm $ARGUMENTS` in the Bash tool and report its output in one or two lines.
If it exits with code 3 (refused by the guardrails), explain why and do not work around it.
If no arguments were given, run `centrala perm show` and summarize what this session added on top of the base.
