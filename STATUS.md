# STATUS
progress: 0/6 (milestones M1–M6 in docs/ROADMAP.md)
last_touched: docs/ROADMAP.md, cmd/claude-budget/main.go, internal/budget/source/source.go, agents/session-files.md

## DONE
- Renamed Szajs-4-Claude → Agentic-101 and laid out sections; claude-budget (live probe first) and the handbook merged; `make test build` green.

## NEXT
- [1/6] M1 tracer bullet `agentic status`: cmd/agentic/main.go, internal/session (TASKS.md parser + table test), reuse internal/budget/source. Spec: docs/ROADMAP.md `## NEXT`.

## PINNED CONTEXT
- One root Go module `github.com/Szmelc-INC/Agentic-101`; Go only in cmd/ + internal/. ctp owns internal/{cli,config,tui,tmux,transcript}; claude-budget owns internal/budget/*.
- Public repo: no personal data. CI is workflow_dispatch only. Every binary ships PKGBUILD + flake + completions.
