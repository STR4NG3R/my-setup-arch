package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/STR4NG3R/my-setup-arch/internal/extras"
)

// Chooser asks for the optional components while the base system installs.
type Chooser struct {
	Catalog   extras.Catalog
	Preselect []string
	// Result receives the chosen IDs once (buffered, size 1).
	Result chan<- []string
}

type extraRow struct {
	header string // non-empty for a group title
	opt    extras.Option
}

type extrasScreen struct {
	rows    []extraRow
	checked map[string]bool
	cursor  int
	top     int
}

func newExtrasScreen(c Chooser) *extrasScreen {
	s := &extrasScreen{checked: map[string]bool{}}
	for _, id := range c.Preselect {
		s.checked[id] = true
	}
	for _, g := range c.Catalog.Groups {
		s.rows = append(s.rows, extraRow{header: g.Title})
		for _, o := range g.Options {
			s.rows = append(s.rows, extraRow{opt: o})
		}
	}
	s.cursor = s.next(-1, 1)
	return s
}

// next returns the first option row after i in direction dir (headers are
// skipped), or i itself when there is none.
func (s *extrasScreen) next(i, dir int) int {
	for j := i + dir; j >= 0 && j < len(s.rows); j += dir {
		if s.rows[j].header == "" {
			return j
		}
	}
	return i
}

func (s *extrasScreen) selected() []extras.Option {
	var out []extras.Option
	for _, r := range s.rows {
		if r.header == "" && s.checked[r.opt.ID] {
			out = append(out, r.opt)
		}
	}
	return out
}

func (s *extrasScreen) ids() []string {
	var out []string
	for _, o := range s.selected() {
		out = append(out, o.ID)
	}
	return out
}

// update handles a key; done reports that the user confirmed.
func (s *extrasScreen) update(k tea.KeyMsg) (done bool) {
	switch k.String() {
	case "up", "k":
		s.cursor = s.next(s.cursor, -1)
	case "down", "j":
		s.cursor = s.next(s.cursor, 1)
	case "pgup":
		for i := 0; i < 8; i++ {
			s.cursor = s.next(s.cursor, -1)
		}
	case "pgdown":
		for i := 0; i < 8; i++ {
			s.cursor = s.next(s.cursor, 1)
		}
	case " ", "x":
		id := s.rows[s.cursor].opt.ID
		s.checked[id] = !s.checked[id]
	case "enter":
		return true
	}
	return false
}

func (s *extrasScreen) view(height int) string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Optional components") + dimStyle.Render("  (pick them now; the base system keeps installing)") + "\n\n")
	listH := max(height-9, 5)
	if s.cursor < s.top+1 {
		s.top = max(s.cursor-1, 0) // keep the group header visible
	}
	if s.cursor >= s.top+listH {
		s.top = s.cursor - listH + 1
	}
	end := min(s.top+listH, len(s.rows))
	for i := s.top; i < end; i++ {
		r := s.rows[i]
		if r.header != "" {
			b.WriteString(warnStyle.Render(r.header) + "\n")
			continue
		}
		box := "[ ]"
		if s.checked[r.opt.ID] {
			box = okStyle.Render("[x]")
		}
		line := box + " " + r.opt.Title
		if i == s.cursor {
			line = curStyle.Render("› ") + line
		} else {
			line = "  " + line
		}
		b.WriteString(line + "\n")
	}
	if end < len(s.rows) {
		b.WriteString(dimStyle.Render("  ↓ more") + "\n")
	}
	if d := s.rows[s.cursor].opt.Desc; d != "" {
		b.WriteString(boxStyle.Render(d) + "\n")
	}
	sel := s.selected()
	login := "none"
	if dm := extras.ChooseDM(sel); dm != "" {
		login = strings.TrimSuffix(dm, ".service")
	} else if extras.HasDesktop(sel) {
		login = "none (start the desktop from the console)"
	}
	fmt.Fprintf(&b, "%d selected · login screen: %s\n", len(sel), login)
	b.WriteString(dimStyle.Render("↑/↓ move · space toggle · enter confirm · ctrl+c cancel the install"))
	return b.String()
}
