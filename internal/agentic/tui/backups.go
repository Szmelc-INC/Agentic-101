package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/state"
	"github.com/Szmelc-INC/Agentic-101/internal/backup"
)

func init() { RegisterScreen(40, func() Screen { return &backupsScreen{} }) }

// backupVerifiedMsg carries the result of an async verify.
type backupVerifiedMsg struct {
	id  string
	res backup.VerifyResult
	err error
}

// backupsScreen is the Backups tab: the backup index (id, age, size, files,
// encryption, scopes), `v` verifies the selected backup in the background.
// Restore stays CLI-only (it rewrites user files); the screen shows the
// command to run.
type backupsScreen struct {
	env    Env
	filter string
	cursor int
	loaded bool
	rows   []backup.Entry
	err    string

	verifying string                         // id being verified
	results   map[string]backup.VerifyResult // by id
}

func (b *backupsScreen) Configure(e Env) { b.env = e }
func (b *backupsScreen) Title() string   { return "Backups" }
func (b *backupsScreen) SetFilter(f string) {
	b.filter = f
	b.cursor = 0
}
func (b *backupsScreen) Keys() []Key {
	return []Key{{"j/k ↑/↓", "select backup"}, {"v", "verify selected (sha256 + contents)"},
		{"r", "reload the backup index"}, {"/", "filter by id or scope"}}
}

func (b *backupsScreen) load() {
	b.loaded = true
	es, err := backup.List()
	b.rows, b.err = es, ""
	if err != nil {
		b.err = err.Error()
	}
}

func (b *backupsScreen) visible() []backup.Entry {
	var out []backup.Entry
	for _, e := range b.rows {
		if contains(b.filter, e.ID, strings.Join(e.Scopes, " "), e.Encrypted) {
			out = append(out, e)
		}
	}
	return out
}

func (b *backupsScreen) Update(msg tea.Msg, _ *state.Report) (Screen, tea.Cmd) {
	switch msg := msg.(type) {
	case ReportMsg:
		b.load()
	case backupVerifiedMsg:
		if b.results == nil {
			b.results = map[string]backup.VerifyResult{}
		}
		if msg.err != nil {
			msg.res = backup.VerifyResult{ID: msg.id, Error: msg.err.Error()}
		}
		b.results[msg.id] = msg.res
		if b.verifying == msg.id {
			b.verifying = ""
		}
	case tea.KeyMsg:
		if !b.loaded {
			b.load()
		}
		vis := b.visible()
		switch msg.String() {
		case "up", "k":
			b.cursor = max(0, b.cursor-1)
		case "down", "j":
			b.cursor = min(max(0, len(vis)-1), b.cursor+1)
		case "home", "g":
			b.cursor = 0
		case "end", "G":
			b.cursor = max(0, len(vis)-1)
		case "v":
			if b.cursor < len(vis) && b.verifying == "" {
				id := vis[b.cursor].ID
				b.verifying = id
				return b, func() tea.Msg {
					res, err := backup.Verify(id, backup.VerifyOptions{NoPrompt: true})
					return backupVerifiedMsg{id: id, res: res, err: err}
				}
			}
		}
	}
	return b, nil
}

func (b *backupsScreen) View(r *state.Report, w, h int) string {
	s := b.env.St
	if !b.loaded {
		b.load()
	}
	now := time.Now()
	if r != nil && !r.At.IsZero() {
		now = r.At
	}
	var sb strings.Builder
	sb.WriteString(s.Header.Render("Backups") + "\n\n")
	if b.err != "" {
		sb.WriteString(s.Danger.Render("index: "+b.err) + "\n")
	}
	vis := b.visible()
	if len(vis) == 0 {
		sb.WriteString(s.Dim.Render("no backups yet: agentic backup run   (schedule: agentic backup schedule install)") + "\n")
		return clip(sb.String(), w, h)
	}
	if b.cursor >= len(vis) {
		b.cursor = len(vis) - 1
	}
	rows := make([][]string, 0, len(vis))
	for i, e := range vis {
		mark := "  "
		if i == b.cursor {
			mark = "▶ "
		}
		rows = append(rows, []string{mark + e.ID, ago(e.Time, now), sizeText(e.Size), itoa(e.Files),
			orDash(e.Encrypted), b.verified(e.ID), trunc(strings.Join(e.Scopes, " "), 48)})
	}
	sb.WriteString(s.Table([]string{"ID", "AGE", "SIZE", "FILES", "ENC", "VERIFIED", "SCOPES"}, rows,
		map[int]bool{2: true, 3: true}))
	sel := vis[b.cursor]
	if res, ok := b.results[sel.ID]; ok {
		switch {
		case !res.OK:
			sb.WriteString(s.Danger.Render("  "+sel.ID+": "+res.Error) + "\n")
		case res.Note != "":
			sb.WriteString(s.Dim.Render("  "+sel.ID+": "+res.Note) + "\n")
		}
	}
	sb.WriteString("\n" + s.Header.Render("restore (CLI)") + "\n")
	sb.WriteString("  agentic backup restore " + sel.ID + " --to /tmp/restore-" + sel.ID + "\n")
	sb.WriteString(s.Dim.Render("  in place: agentic backup restore "+sel.ID+" --dry-run   (takes an undo point first)") + "\n")
	return clip(sb.String(), w, h)
}

func (b *backupsScreen) verified(id string) string {
	if b.verifying == id {
		return b.env.St.Silver.Render("checking…")
	}
	res, ok := b.results[id]
	switch {
	case !ok:
		return b.env.St.Dim.Render("-")
	case !res.OK:
		return b.env.St.Danger.Render("FAILED")
	case !res.TarChecked:
		return b.env.St.Accent.Render("sha ok")
	}
	return b.env.St.Accent.Render("ok")
}

func sizeText(n int64) string {
	switch {
	case n >= 10<<20:
		return fmt.Sprintf("%dM", n>>20)
	case n >= 10<<10:
		return fmt.Sprintf("%dK", n>>10)
	}
	return fmt.Sprintf("%dB", n)
}
