# Brief template (paste into the agent prompt)

**Goal:** <one sentence outcome>.  **Task id:** <N> in TASKS.md.

**Files (you own only these):** <path> lines <a-b>; <path> ...
**Do not touch:** <paths owned by others>.

**Constraints:** <style, privacy rules, no nested agents, no merging>.
**Gotchas:** <known traps, so you do not rediscover them>.
**Verify:** `<exact command>` must pass; paste the result in the PR body.

**Log (append one line per step, HH:MM step -> result -> next):** <absolute path>
If unwritable, put the line in the WIP commit message. Commit and push WIP after every step.

**Deliverable:** report of at most 15 lines: branch, PR URL, files, check results, open questions. No diffs.
