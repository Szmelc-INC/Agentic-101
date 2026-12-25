# STATUS
progress: 6/6 (milestones M1–M6 in docs/ROADMAP.md; v0.3.0)
last_touched: packaging/arch/PKGBUILD, flake.nix, Makefile, completions/, docs/ROADMAP.md, docs/README.md, README.md

## DONE
- M1–M6 merged (#14 status, #16/#18 TUI, #17 ARMY, #19 profiles, #20 harnesses, #21 backups); v0.3.0 packaging (backup units, docs, completions). `make test build` green; `nix build` green.

## NEXT
- Polish from the Known gaps of docs/agentic-*.md (file locks for ledger/index, CODEX_HOME, Grok CLI, Cohere).

## PINNED CONTEXT
- One root Go module `github.com/Szmelc-INC/Agentic-101`; Go only in cmd/ + internal/. ctp owns internal/{cli,config,tui,tmux,transcript}; claude-budget owns internal/budget/*; agentic owns internal/{agentic,provider,session,harness,snapshot,profile,backup,army}.
- Public repo: no personal data. CI is workflow_dispatch only. Every binary ships PKGBUILD + flake + completions.
