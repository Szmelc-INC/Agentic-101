AUTOPILOT RANKER — unattended pass right after a 5h reset, before any worker starts. Do NOT do the tasks; only rank the queue.
Goal: the highest leverage per token first.
1. `{{.Self}} rank show --all` lists the candidates (ID · tier · score · U V I C R · scored at · updated · title).
   Score every task that is unscored or was updated after its score: read only the head of `sz show ID` (~25 lines).
2. Per task run `{{.Self}} score ID V I C R "≤12-word why"` (1–5 each; U is computed from deps, not yours):
   V = end-to-end value for the owner's goals, I = how much of a contract/interface it locks, C = context and time cost,
   R = rework risk.
3. Fix the task graph only where clearly wrong (≤10 `sz set` writes in total): missing deps between listed tasks
   (`sz set ID deps=…`) or an obvious duplicate (`status=dropped -m "dup of X"`). Never change tasks assigned to a person,
   never untag work the owner asked for.
4. Final answer ≤8 lines: the top 5 of the new order and what you changed.
