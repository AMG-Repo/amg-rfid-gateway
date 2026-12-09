package screens

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Nox dark tokens (design/system.md). Truecolor hex; lipgloss/termenv degrades
// them to the nearest 256/16 color on smaller palettes.
var (
	ColorBgPrimary     = lipgloss.Color("#05080f")
	ColorBgSecondary   = lipgloss.Color("#0d1726")
	ColorTextPrimary   = lipgloss.Color("#e6f1fa")
	ColorTextSecondary = lipgloss.Color("#86a0bc")
	ColorBorder        = lipgloss.Color("#2a5585")
	ColorBorderCtl     = lipgloss.Color("#3a78b8")
	ColorRing          = lipgloss.Color("#3fe0f0")
	ColorHeading       = lipgloss.Color("#33d1c6")
	ColorSuccess       = lipgloss.Color("#7ee0b5")
	ColorWarning       = lipgloss.Color("#e8b65f")
	ColorError         = lipgloss.Color("#ff6275")
	ColorAccent        = lipgloss.Color("#a9d4f5")
)

// Theme holds the shared Nox styles. Every style carries the solid background.
type Theme struct {
	Base      lipgloss.Style
	Text      lipgloss.Style
	Dim       lipgloss.Style
	Key       lipgloss.Style
	Heading   lipgloss.Style
	Success   lipgloss.Style
	Warning   lipgloss.Style
	Error     lipgloss.Style
	TabActive lipgloss.Style
}

// NoxTheme returns the shared Nox theme.
func NoxTheme() Theme {
	base := lipgloss.NewStyle().Background(ColorBgPrimary).Foreground(ColorTextPrimary)
	return Theme{
		Base:      base,
		Text:      base,
		Dim:       base.Foreground(ColorTextSecondary),
		Key:       base.Foreground(ColorAccent),
		Heading:   base.Foreground(ColorHeading).Bold(true),
		Success:   base.Foreground(ColorSuccess),
		Warning:   base.Foreground(ColorWarning),
		Error:     base.Foreground(ColorError),
		TabActive: lipgloss.NewStyle().Background(ColorRing).Foreground(ColorBgPrimary).Bold(true),
	}
}

// Truncate cuts s to width cells, ending in "…" when it was longer. Never wraps.
func Truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(s, width, "…")
}

// PadRight truncates or pads s with background-filled spaces to exactly width cells.
func PadRight(t Theme, s string, width int) string {
	s = Truncate(s, width)
	if gap := width - ansi.StringWidth(s); gap > 0 {
		s += t.Base.Render(strings.Repeat(" ", gap))
	}
	return s
}

// SpreadLine renders left and right in exactly width cells; left wins when they collide.
func SpreadLine(t Theme, left, right string, width int) string {
	lw, rw := ansi.StringWidth(left), ansi.StringWidth(right)
	if lw+1+rw > width {
		return PadRight(t, left, width)
	}
	return left + t.Base.Render(strings.Repeat(" ", width-lw-rw)) + right
}

// Box draws a rounded box of exactly width×(len(lines)+2) cells. The title sits
// on the top border; inner lines are truncated with "…", never wrapped.
func Box(t Theme, title string, titleStyle lipgloss.Style, border lipgloss.Color, lines []string, width int) []string {
	if width < 4 {
		width = 4
	}
	b := t.Base.Foreground(border)
	inner := width - 2
	top := b.Render("╭")
	used := 1
	if title != "" {
		maxTitle := width - 6
		ttl := Truncate(title, maxTitle)
		top += b.Render("─ ") + titleStyle.Render(ttl) + b.Render(" ")
		used += 3 + ansi.StringWidth(ttl)
	}
	top += b.Render(strings.Repeat("─", max(0, width-used-1)) + "╮")
	out := []string{top}
	for _, l := range lines {
		out = append(out, b.Render("│")+t.Base.Render(" ")+PadRight(t, l, inner-2)+t.Base.Render(" ")+b.Render("│"))
	}
	out = append(out, b.Render("╰"+strings.Repeat("─", inner)+"╯"))
	return out
}

// Frame forces content into exactly width×height cells with an opaque
// background: lines are truncated/padded, missing rows are filled, and every
// ANSI reset re-applies the background so no terminal cell shows through.
func Frame(t Theme, content string, width, height int) string {
	bgSeq := backgroundSeq(t)
	lines := strings.Split(content, "\n")
	out := make([]string, height)
	for i := range out {
		line := ""
		if i < len(lines) {
			line = strings.TrimRight(lines[i], "\r")
		}
		line = PadRight(t, line, width)
		if bgSeq != "" {
			line = bgSeq + strings.NewReplacer("\x1b[0m", "\x1b[0m"+bgSeq, "\x1b[m", "\x1b[m"+bgSeq).Replace(line) + "\x1b[0m"
		}
		out[i] = line
	}
	return strings.Join(out, "\n")
}

func backgroundSeq(t Theme) string {
	marked := t.Base.Render("X")
	if i := strings.Index(marked, "X"); i > 0 {
		return marked[:i]
	}
	return ""
}
