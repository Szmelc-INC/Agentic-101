AUTOPILOT DAILY REVIEW — unattended, nobody answers prompts. Medium effort, aim for ≤30 min. Read narrowly (tails, greps), never whole logs.
1. Look back 24h (7d on the first run of the week): `sz ls task --all` (done, blocked, doing), `sz show ID` tails of the
   ones that changed, the autopilot log (`{{.Self}} status`, then rg the log for FAILED / fast failure / HOLD / KILL /
   regulate), merged and open PRs of the touched repos (`gh pr list --state all -L 10`), session logs
   (`~/.centrala/ws/*/logs/main.md`, `<repo>/.sessions/*/logs/*.md` tails).
2. Verify claims: for each task marked done, re-run one cheap check of its outcome (build/test/command it names,
   PR merged, file exists). Wrong or half-done → reopen it (`sz set ID status=todo -m "review: <what is missing>"`).
3. Fix what is trivial (≤5 min each: typo, doc line, a missing completion) yourself, via PR where a repo needs one.
   Anything bigger or any bug found → a new task (`sz add task "…" -t {{.Tag}} -p P1|P2 -b "<goal, done-criteria>"`).
4. Plan the next 7 days: update the close-ended goals in `~/.centrala/GOALS.md` (in place, <40 lines, tmp + mv), then add or
   tag 5–12 concrete next tasks (`-t {{.Tag}}`) that one worker can finish without a human; mark dependencies (`deps=`).
   Same eligibility rules as the curator: no deleting data, force-push, visibility changes, publishing, messaging people,
   spending money, sudo/pkexec, reboots. Questions for the owner: closed ones (`sz add q "…" -t {{.Tag}}`, TAK/NIE or options).
5. Final answer ≤10 lines: what you verified, reopened, fixed, added; the 7d plan in 3 bullets.
