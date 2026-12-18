package ui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/STR4NG3R/my-setup-arch/internal/worldmap"
)

// tzPanel shows the highlighted time zone on a world map, with its local
// time and UTC offset.
type tzPanel struct {
	zone string
	cols int // map width; 0 hides the map on very small consoles
}

const tzMapCols = 64 // fits the 80 columns of the Linux console

func (z *tzPanel) Cursor(it item) tea.Cmd { z.zone = it.Value; return nil }
func (z *tzPanel) Key(tea.KeyMsg) tea.Cmd { return nil }
func (z *tzPanel) Msg(tea.Msg) tea.Cmd    { return nil }

// Height picks the largest map that leaves room for the list.
func (z *tzPanel) Height(termH int) int {
	switch {
	case termH >= 36:
		z.cols = tzMapCols
	case termH >= 28:
		z.cols = 40
	default:
		z.cols = 0
		return 1
	}
	return worldmap.Rows(z.cols) + 2
}

func (z *tzPanel) View(_ bool, width int) string {
	cols := z.cols
	if width > 0 {
		cols = min(cols, width-2)
	}
	c, kind := worldmap.Locate(z.zone)
	var b strings.Builder
	if cols > 0 {
		b.WriteString(worldmap.Render(cols, c.Lat, c.Lon, kind != worldmap.NoPlace) + "\n")
	}
	info := z.zone
	if loc, err := time.LoadLocation(z.zone); err == nil {
		now := time.Now().In(loc)
		info += "  ·  " + now.Format("15:04") + " local time  ·  UTC" + now.Format("-07:00")
	}
	switch kind {
	case worldmap.Exact:
		info += "  ·  " + c.String()
	case worldmap.ByOffset:
		info += dimStyle.Render("  ·  generic zone: marked on the equator by its UTC offset")
	default:
		info += dimStyle.Render("  ·  no position")
	}
	b.WriteString(fmt.Sprint(info))
	return b.String()
}
