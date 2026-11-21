package output

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// Style is a named lipgloss style. Text styled with it must read the same
// when colour is off.
type Style struct{ lipgloss.Style }

var (
	StyleError   = Style{lipgloss.NewStyle().Foreground(lipgloss.Red).Bold(true)}
	StyleWarning = Style{lipgloss.NewStyle().Foreground(lipgloss.Yellow)}
	StyleSuccess = Style{lipgloss.NewStyle().Foreground(lipgloss.Green)}
	StyleMuted   = Style{lipgloss.NewStyle().Faint(true)}
	StyleStrong  = Style{lipgloss.NewStyle().Bold(true)}
)

// Paint renders text in a style when colour is on, and returns it unchanged
// otherwise.
func (p *Printer) Paint(style Style, text string) string {
	if !p.Color {
		return text
	}
	return style.Render(text)
}

// prefixPalette cycles task prefixes through colours that read on light and
// dark terminals.
var prefixPalette = []color.Color{
	lipgloss.Cyan, lipgloss.Yellow, lipgloss.Green, lipgloss.Blue, lipgloss.Magenta,
	lipgloss.BrightCyan, lipgloss.BrightYellow, lipgloss.BrightGreen, lipgloss.BrightBlue, lipgloss.BrightMagenta,
}

// Prefix returns a task label padded to width and a separator, coloured by
// its index so neighbouring tasks are easy to tell apart.
func (p *Printer) Prefix(label string, width int, index int) string {
	padded := lipgloss.NewStyle().Width(width).Render(label) + " │"
	style := Style{lipgloss.NewStyle().Foreground(prefixPalette[index%len(prefixPalette)])}
	return p.Paint(style, padded)
}
