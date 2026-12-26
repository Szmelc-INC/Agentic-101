# agentic tui

Full-screen dashboard over the same `state.Report` as `agentic status`.

```
agentic tui [--refresh 30s] [--tab autopilot]     # bare `agentic` on a terminal (stdin and stdout TTY) opens it too
```

| Key | Action |
|---|---|
| `tab` / `shift+tab`, `1`..`9` | switch tab |
| `/` | filter the active tab (`enter` keeps, `esc` clears; switching tabs clears) |
| `:` | command palette: `status`, `sessions`, `profiles`, `backups`, `army`, `goto N`, `refresh`, `help`, `quit` (`Tab` completes) |
| `r` | refresh now (also automatic every `--refresh`) |
| `?` | help overlay (markdown via glamour) |
| `q`, `ctrl+c` | quit |

Tabs: Status (providers with 5h/7d gauges, tier and max agents, running agents = `doing` tasks with a runner other
than `main`, with the last line of `logs/<runner>.md`), Sessions (table; `enter` opens the board: tasks, `GOALS.md`,
last 3 lines of each `logs/*.md`; `esc` back). Profiles (M3), Backups (M4) and ARMY (M5) have their own screens; Centrala (60) lists [centrala](centrala.md) workspaces: `enter` resumes one in claude (the TUI suspends meanwhile), `d` marks it done. `centrala tui` opens straight on that tab. Autopilot (70) shows the [worker pool](agentic-autopilot.md): `p` pauses or resumes, `m` next mode, `+`/`-` worker cap, `t` tick now, `x` stops the selected worker after a confirmation.

## Adding a tab

```go
func init() { tui.RegisterScreen(30, func() tui.Screen { return &myScreen{} }) }
```

`tui.Screen` is `Title`, `Update(msg, *state.Report)`, `View(*state.Report, w, h)`, `Keys`. Registering the order of a
placeholder (Profiles 30, Backups 40, ARMY 50) replaces it. Optional interfaces: `Configurable` (gets styles),
`Filterer` (gets the `/` filter). Screens get `tui.ReportMsg` after every refresh.
Messages from background loads reach only the active tab, unless they implement `Addressed`.

The TUI never changes configs; the only files it writes are the ARMY ledger (`$XDG_DATA_HOME/agentic/ledger.json`), like `agentic army status`, and a workspace's `MISSION.md` when you press `d` on the Centrala tab, and the autopilot state files behind the keys of its tab. Data loads in a `tea.Cmd`, so the UI never blocks on a slow provider.
