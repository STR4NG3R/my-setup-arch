package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/STR4NG3R/my-setup-arch/internal/install"
)

var palette = []lipgloss.Color{"#7aa2f7", "#9ece6a", "#e0af68", "#bb9af7", "#f7768e", "#7dcfff", "#ff9e64", "#73daca"}

// minFreeMiB hides the few MiB of alignment slack that every layout leaves.
const minFreeMiB = 64

var freeColor = lipgloss.Color("#414868")

// barWidths splits width columns among the sizes proportionally. Every
// non-empty size gets at least one column and the widths add up to width
// (largest-remainder rounding).
func barWidths(sizes []int, width int) []int {
	total := 0
	for _, s := range sizes {
		total += s
	}
	w := make([]int, len(sizes))
	if total == 0 || width <= 0 {
		return w
	}
	rem := make([]float64, len(sizes))
	sum := 0
	for i, s := range sizes {
		ideal := float64(s) * float64(width) / float64(total)
		w[i] = int(ideal)
		rem[i] = ideal - float64(w[i])
		if s > 0 && w[i] == 0 {
			w[i], rem[i] = 1, 0
		}
		sum += w[i]
	}
	for sum < width {
		best := 0
		for i := range rem {
			if rem[i] > rem[best] {
				best = i
			}
		}
		w[best]++
		rem[best] = -1
		sum++
	}
	for sum > width {
		big := 0
		for i := range w {
			if w[i] > w[big] {
				big = i
			}
		}
		if w[big] <= 1 {
			break
		}
		w[big]--
		sum--
	}
	return w
}

// size renders MiB as "512 MiB" or "12.5 GiB".
func size(mib int) string {
	if mib < 1024 {
		return fmt.Sprintf("%d MiB", mib)
	}
	return fmt.Sprintf("%.1f GiB", float64(mib)/1024)
}

// renderBar draws the disk as one coloured bar: a segment per partition plus
// the unallocated space.
func renderBar(parts []install.Partition, diskMiB, width int) string {
	sizes := make([]int, 0, len(parts)+1)
	used := 0
	for _, p := range parts {
		sizes = append(sizes, p.SizeMiB)
		used += p.SizeMiB
	}
	free := diskMiB - used
	if free >= minFreeMiB {
		sizes = append(sizes, free)
	}
	widths := barWidths(sizes, width)
	var b strings.Builder
	for i, w := range widths {
		if w == 0 {
			continue
		}
		label, color := "", freeColor
		if i < len(parts) {
			label, color = parts[i].Label(), palette[i%len(palette)]
		}
		r := []rune(label)
		if len(r) > w {
			r = nil // a truncated name would mislead (/boot shown as "/"): keep only the colour
		}
		pad := w - len(r)
		text := strings.Repeat(" ", pad/2) + string(r) + strings.Repeat(" ", pad-pad/2)
		fg := lipgloss.Color("#1a1b26")
		if i >= len(parts) {
			fg = lipgloss.Color("#a9b1d6")
		}
		b.WriteString(lipgloss.NewStyle().Background(color).Foreground(fg).Bold(true).Render(text))
	}
	return b.String()
}

// legend lists the partitions with the same colours as the bar.
func legend(parts []install.Partition, diskMiB int) string {
	var b strings.Builder
	used := 0
	for i, p := range parts {
		used += p.SizeMiB
		sw := lipgloss.NewStyle().Foreground(palette[i%len(palette)]).Render("■")
		fs := p.FS
		if fs == "" {
			fs = "-"
		}
		note := ""
		if p.Rest {
			note = dimStyle.Render("  the rest")
		}
		fmt.Fprintf(&b, "%s %-8s %10s %5.1f%%  %-6s%s\n", sw, p.Label(), size(p.SizeMiB), float64(p.SizeMiB)*100/float64(max(diskMiB, 1)), fs, note)
	}
	if free := diskMiB - used; free >= minFreeMiB {
		sw := lipgloss.NewStyle().Foreground(freeColor).Render("■")
		fmt.Fprintf(&b, "%s %-8s %10s %5.1f%%\n", sw, "free", size(free), float64(free)*100/float64(max(diskMiB, 1)))
	}
	return b.String()
}
