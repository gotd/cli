package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"

	"github.com/gotd/cli/internal/client"
)

// Theme holds the styles. Colors are ANSI palette indexes, so they follow
// the terminal's theme.
type Theme struct {
	Accent     color.Color
	Faint      lipgloss.Style
	Bold       lipgloss.Style
	Error      lipgloss.Style
	Selected   lipgloss.Style
	Tab        lipgloss.Style
	TabActive  lipgloss.Style
	Badge      lipgloss.Style
	BadgeMuted lipgloss.Style
	Draft      lipgloss.Style
	Typing     lipgloss.Style
	Service    lipgloss.Style
	Media      lipgloss.Style
	Code       lipgloss.Style
	Link       lipgloss.Style
	Mention    lipgloss.Style
	Quote      lipgloss.Style
	Date       lipgloss.Style
	Gutter     lipgloss.Style
	Border     lipgloss.Style
	Status     lipgloss.Style
	Overlay    lipgloss.Style
	// Names color authors, like Telegram's seven peer colors.
	Names []lipgloss.Style
}

// DefaultTheme returns the default theme.
func DefaultTheme() Theme {
	accent := lipgloss.Color("4")
	names := []string{"1", "3", "5", "2", "6", "4", "13"}
	t := Theme{
		Accent:     accent,
		Faint:      lipgloss.NewStyle().Faint(true),
		Bold:       lipgloss.NewStyle().Bold(true),
		Error:      lipgloss.NewStyle().Foreground(lipgloss.Color("1")),
		Selected:   lipgloss.NewStyle().Reverse(true),
		Tab:        lipgloss.NewStyle().Padding(0, 1).Faint(true),
		TabActive:  lipgloss.NewStyle().Padding(0, 1).Bold(true).Underline(true).Foreground(accent),
		Badge:      lipgloss.NewStyle().Bold(true).Foreground(accent),
		BadgeMuted: lipgloss.NewStyle().Faint(true),
		Draft:      lipgloss.NewStyle().Foreground(lipgloss.Color("1")),
		Typing:     lipgloss.NewStyle().Foreground(accent).Italic(true),
		Service:    lipgloss.NewStyle().Faint(true).Italic(true),
		Media:      lipgloss.NewStyle().Foreground(lipgloss.Color("6")),
		Code:       lipgloss.NewStyle().Foreground(lipgloss.Color("3")),
		Link:       lipgloss.NewStyle().Foreground(accent).Underline(true),
		Mention:    lipgloss.NewStyle().Foreground(accent),
		Quote:      lipgloss.NewStyle().Italic(true),
		Date:       lipgloss.NewStyle().Faint(true),
		Gutter:     lipgloss.NewStyle().Foreground(accent),
		Border:     lipgloss.NewStyle().Faint(true),
		Status:     lipgloss.NewStyle().Faint(true),
		Overlay: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(accent).
			Padding(0, 1),
	}
	for _, c := range names {
		t.Names = append(t.Names, lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(c)))
	}
	return t
}

// Name returns the style of a peer's name.
func (t Theme) Name(id client.PeerID) lipgloss.Style {
	if id.ID < 0 {
		return t.Names[0]
	}
	return t.Names[id.ID%int64(len(t.Names))]
}
