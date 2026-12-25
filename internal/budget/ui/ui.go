// Package ui holds the shared lipgloss styles, gauges and table renderer used
// by the CLI and the TUI.
package ui

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/config"
)

// Styles is the resolved palette.
type Styles struct {
	C          config.Colors
	Title      lipgloss.Style // accent fill, white text
	Accent     lipgloss.Style
	Danger     lipgloss.Style
	Silver     lipgloss.Style
	Dim        lipgloss.Style
	Bold       lipgloss.Style
	Highlight  lipgloss.Style // aquamarine fill, black text (sparingly)
	DangerFill lipgloss.Style
	Line       lipgloss.Style
	Box        lipgloss.Style
	Header     lipgloss.Style
}

// DisableColor turns all styling off (--no-color / NO_COLOR).
func DisableColor() { lipgloss.SetColorProfile(termenv.Ascii) }

// ColorWanted reports whether NO_COLOR is unset.
func ColorWanted() bool { return os.Getenv("NO_COLOR") == "" }

// New builds styles from colors.
func New(c config.Colors) Styles {
	col := func(h string) lipgloss.Color { return lipgloss.Color(h) }
	return Styles{
		C:          c,
		Title:      lipgloss.NewStyle().Background(col(c.Accent)).Foreground(col("#ffffff")).Bold(true).Padding(0, 1),
		Accent:     lipgloss.NewStyle().Foreground(col(c.AccentText)),
		Danger:     lipgloss.NewStyle().Foreground(col(c.DangerText)),
		Silver:     lipgloss.NewStyle().Foreground(col(c.Silver)),
		Dim:        lipgloss.NewStyle().Foreground(col(c.Dim)),
		Bold:       lipgloss.NewStyle().Bold(true).Foreground(col(c.Silver)),
		Highlight:  lipgloss.NewStyle().Background(col(c.Highlight)).Foreground(col("#000000")).Bold(true).Padding(0, 1),
		DangerFill: lipgloss.NewStyle().Background(col(c.Danger)).Foreground(col("#ffffff")).Bold(true).Padding(0, 1),
		Line:       lipgloss.NewStyle().Foreground(col(c.Line)),
		Box:        lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(col(c.Line)).Padding(0, 1),
		Header:     lipgloss.NewStyle().Foreground(col(c.AccentText)).Bold(true),
	}
}

// Pct colors a percentage: danger above the pace line (plus margin), accent below.
func (s Styles) Pct(v, paceLine float64) string {
	txt := fmt.Sprintf("%3.0f%%", v)
	if v > paceLine {
		return s.Danger.Bold(true).Render(txt)
	}
	return s.Accent.Bold(true).Render(txt)
}

// Gauge draws a width-cell bar for pct with a pace marker (paceLine<0 = none).
func (s Styles) Gauge(pct, paceLine float64, width int) string {
	if width < 4 {
		width = 4
	}
	fill := int(pct/100*float64(width) + 0.5)
	fill = max(0, min(width, fill))
	mark := -1
	if paceLine >= 0 {
		mark = min(width-1, int(paceLine/100*float64(width)))
	}
	on := s.Accent
	if paceLine >= 0 && pct > paceLine {
		on = s.Danger
	}
	var b strings.Builder
	for i := 0; i < width; i++ {
		switch {
		case i == mark:
			b.WriteString(s.Silver.Render("│"))
		case i < fill:
			b.WriteString(on.Render("█"))
		default:
			b.WriteString(s.Line.Render("░"))
		}
	}
	return b.String()
}

// Table renders an aligned table; header row styled, columns padded by
// display width so ANSI cells align.
func (s Styles) Table(head []string, rows [][]string, rightAlign map[int]bool) string {
	widths := make([]int, len(head))
	for i, h := range head {
		widths[i] = lipgloss.Width(h)
	}
	for _, r := range rows {
		for i, c := range r {
			if i < len(widths) {
				widths[i] = max(widths[i], lipgloss.Width(c))
			}
		}
	}
	pad := func(c string, i int) string {
		gap := strings.Repeat(" ", widths[i]-lipgloss.Width(c))
		if rightAlign[i] {
			return gap + c
		}
		return c + gap
	}
	var b strings.Builder
	var hs []string
	for i, h := range head {
		hs = append(hs, s.Header.Render(pad(h, i)))
	}
	b.WriteString(strings.Join(hs, "  ") + "\n")
	total := 0
	for _, w := range widths {
		total += w + 2
	}
	b.WriteString(s.Line.Render(strings.Repeat("─", max(0, total-2))) + "\n")
	for _, r := range rows {
		var cs []string
		for i := range head {
			c := ""
			if i < len(r) {
				c = r[i]
			}
			cs = append(cs, pad(c, i))
		}
		b.WriteString(strings.Join(cs, "  ") + "\n")
	}
	return b.String()
}
