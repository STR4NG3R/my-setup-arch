// Package ui contains the terminal interfaces (bubbletea) and the plain-text
// fallback used when there is no TTY.
package ui

import "github.com/charmbracelet/lipgloss"

var (
	accent = lipgloss.Color("#7aa2f7")
	green  = lipgloss.Color("#9ece6a")
	red    = lipgloss.Color("#f7768e")
	yellow = lipgloss.Color("#e0af68")
	grey   = lipgloss.Color("#565f89")

	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(accent)
	dimStyle   = lipgloss.NewStyle().Foreground(grey)
	okStyle    = lipgloss.NewStyle().Foreground(green)
	errStyle   = lipgloss.NewStyle().Foreground(red)
	warnStyle  = lipgloss.NewStyle().Foreground(yellow)
	curStyle   = lipgloss.NewStyle().Bold(true).Foreground(accent)
	boxStyle   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(grey).Padding(0, 1)
)

func header(title string) string {
	return titleStyle.Render("▌ arch-setup · "+title) + "\n"
}
