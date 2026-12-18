package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/STR4NG3R/my-setup-arch/internal/engine"
	"github.com/STR4NG3R/my-setup-arch/internal/sysinfo"
)

type menu struct {
	steps   []engine.Step
	skip    []string // reason per step, "" if applicable
	sel     []bool
	cursor  int
	top     int
	h       int
	info    []string
	title   string
	started bool
	quit    bool
}

// SelectSteps shows the checklist and returns the chosen steps, or ok=false
// if the user quit.
func SelectSteps(env *engine.Env, steps []engine.Step, info sysinfo.Info) (chosen []engine.Step, ok bool) {
	m := &menu{steps: steps, title: "post-install", h: 20}
	m.skip = make([]string, len(steps))
	m.sel = make([]bool, len(steps))
	for i, s := range steps {
		if s.Skip != nil {
			m.skip[i] = s.Skip(env)
		}
		m.sel[i] = s.Default && m.skip[i] == ""
	}
	m.info = infoLines(info)
	res, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	if err != nil {
		return nil, false
	}
	fm := res.(*menu)
	if !fm.started {
		return nil, false
	}
	for i, s := range steps {
		if fm.sel[i] {
			chosen = append(chosen, s)
		}
	}
	return chosen, true
}

func infoLines(i sysinfo.Info) []string {
	gpu := strings.Join(i.GPUs, " + ")
	if gpu == "" {
		gpu = "not detected"
	}
	boot := "BIOS"
	if i.UEFI {
		boot = "UEFI"
	}
	bt := "no"
	if i.Bluetooth {
		bt = "yes"
	}
	return []string{
		fmt.Sprintf("CPU: %s (%s)  ·  GPU: %s", orDash(i.CPUModel), orDash(i.CPUVendor), gpu),
		fmt.Sprintf("Boot: %s  ·  Bluetooth: %s  ·  Root: %s", boot, bt, orDash(i.RootFS)),
	}
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func (m *menu) Init() tea.Cmd { return nil }

func (m *menu) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.h = max(msg.Height-10, 5)
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc":
			m.quit = true
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.steps)-1 {
				m.cursor++
			}
		case " ", "x":
			if m.skip[m.cursor] == "" {
				m.sel[m.cursor] = !m.sel[m.cursor]
			}
		case "a":
			all := true
			for i := range m.sel {
				if m.skip[i] == "" && !m.sel[i] {
					all = false
				}
			}
			for i := range m.sel {
				m.sel[i] = !all && m.skip[i] == ""
			}
		case "enter":
			m.started = true
			return m, tea.Quit
		}
		if m.cursor < m.top {
			m.top = m.cursor
		}
		if m.cursor >= m.top+m.h {
			m.top = m.cursor - m.h + 1
		}
	}
	return m, nil
}

func (m *menu) View() string {
	var b strings.Builder
	b.WriteString(header(m.title))
	for _, l := range m.info {
		b.WriteString(dimStyle.Render(l) + "\n")
	}
	b.WriteString("\n")
	end := min(m.top+m.h, len(m.steps))
	for i := m.top; i < end; i++ {
		s := m.steps[i]
		box := "[ ]"
		if m.sel[i] {
			box = "[x]"
		}
		line := fmt.Sprintf("%s %s", box, s.Title)
		switch {
		case m.skip[i] != "":
			line = dimStyle.Render(fmt.Sprintf("  [-] %s (%s)", s.Title, m.skip[i]))
		case i == m.cursor:
			line = curStyle.Render("› " + line)
		default:
			line = "  " + line
		}
		b.WriteString(line + "\n")
	}
	if len(m.steps) > m.h {
		b.WriteString(dimStyle.Render(fmt.Sprintf("  … %d/%d\n", m.cursor+1, len(m.steps))))
	}
	b.WriteString("\n")
	if d := m.steps[m.cursor].Desc; d != "" {
		b.WriteString(boxStyle.Render(d) + "\n")
	}
	b.WriteString(dimStyle.Render("↑/↓ move · space toggle · a all/none · enter run · q quit"))
	return b.String()
}
