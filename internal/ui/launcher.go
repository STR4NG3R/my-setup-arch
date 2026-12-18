package ui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/STR4NG3R/my-setup-arch/internal/sysinfo"
)

type launcher struct {
	p      *pickerScreen
	choice string
	quit   bool
}

// PickMode asks which of the two modes to run: "install" (clean install from
// the live USB) or "setup" (configure an already installed Arch). The option
// matching the detected environment is preselected.
func PickMode(info sysinfo.Info) (mode string, ok bool) {
	l := &launcher{}
	l.p = newPicker("mode", "What do you want to do?", []item{
		{Label: "Clean Arch install (from this USB)", Value: "install",
			Desc: "Keyboard, WiFi, time zone, language, disk, user and base system. It can erase a disk."},
		{Label: "Configure an already installed Arch", Value: "setup",
			Desc: "Drivers, Hyprland, dotfiles, zram, fstrim… Runs as your user and never touches disks."},
	}, func(it item) tea.Cmd { l.choice = it.Value; return tea.Quit })
	if !info.Live {
		l.p.cursor = 1
	}
	res, err := tea.NewProgram(l, tea.WithAltScreen()).Run()
	if err != nil {
		return "", false
	}
	fl := res.(*launcher)
	return fl.choice, fl.choice != ""
}

func (l *launcher) Init() tea.Cmd { return nil }

func (l *launcher) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok && (k.String() == "ctrl+c" || k.String() == "esc" || k.String() == "q") {
		return l, tea.Quit
	}
	var c tea.Cmd
	l.p, c = updatePicker(l.p, msg)
	return l, c
}

func (l *launcher) View() string { return l.p.View() }

func updatePicker(p *pickerScreen, msg tea.Msg) (*pickerScreen, tea.Cmd) {
	s, c := p.Update(msg)
	return s.(*pickerScreen), c
}
