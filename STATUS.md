# STATUS
progress: 3/6 (milestones M1–M6 in docs/ROADMAP.md)
last_touched: internal/agentic/tui/army.go, internal/agentic/tui/army_test.go, docs/ROADMAP.md, README.md, .gitignore

## DONE
- M1 status (#14), M2 TUI (#16), M5 ARMY (#17) + TUI ARMY tab; claude-budget oauth/free sources (#13, #15). `make test build` green; `nix build` of all 3 packages green.

## NEXT
- [4/6] M3 profiles+snapshots (PR in flight), then M4 backups and M6 harnesses/packaging in parallel.

## PINNED CONTEXT
- One root Go module `github.com/Szmelc-INC/Agentic-101`; Go only in cmd/ + internal/. ctp owns internal/{cli,config,tui,tmux,transcript}; claude-budget owns internal/budget/*; agentic owns internal/{agentic,provider,session,...}.
- Public repo: no personal data. CI is workflow_dispatch only. Every binary ships PKGBUILD + flake + completions.
