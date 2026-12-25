# STATUS
progress: 1/6 (milestones M1–M6 in docs/ROADMAP.md)
last_touched: cmd/agentic/main.go, internal/agentic/cli/root.go, internal/agentic/cli/status.go, internal/agentic/state/state.go, internal/provider/provider.go, internal/provider/claude/claude.go, internal/session/session.go, docs/ROADMAP.md

## DONE
- M1: `agentic status [--json]` (claude provider via the free oauth usage source + session boards); contracts frozen (ROADMAP `## Contracts`); `make test build completions` green.

## NEXT
- [2/6] In parallel: M2 TUI (internal/agentic/tui), M3 profiles+snapshots (internal/profile, internal/snapshot), M5 ARMY (internal/provider/*, internal/agentic/cli/army.go). Then M4, M6.

## PINNED CONTEXT
- One root Go module `github.com/Szmelc-INC/Agentic-101`; Go only in cmd/ + internal/. ctp owns internal/{cli,config,tui,tmux,transcript}; claude-budget owns internal/budget/*; agentic owns internal/{agentic,provider,session,...}.
- Public repo: no personal data. CI is workflow_dispatch only. Every binary ships PKGBUILD + flake + completions.
