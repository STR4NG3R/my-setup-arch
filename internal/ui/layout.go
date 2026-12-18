package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/STR4NG3R/my-setup-arch/internal/install"
)

// layoutEnv is what both layout screens need to know about the target.
type layoutEnv struct {
	disk      string
	diskMiB   int // the whole disk, or the free region when appendOnly
	uefi      bool
	defaultFS string
	ramMiB    int
	// appendOnly: the partitions go into free space beside another system, so
	// there is no new EFI partition to show or edit.
	appendOnly bool
}

// caption describes what the layout applies to.
func (l layoutEnv) caption() string {
	if l.appendOnly {
		return "(" + size(l.diskMiB) + " of free space; nothing that exists is touched)"
	}
	return "(" + size(l.diskMiB) + ", the whole disk will be erased)"
}

// esp reports whether the layout includes a new EFI system partition.
func (l layoutEnv) esp() bool { return l.uefi && !l.appendOnly }

func (l layoutEnv) resolve(specs []install.PartSpec) ([]install.Partition, error) {
	return install.ResolveLayout(specs, install.LayoutOpts{Disk: l.disk, UEFI: l.uefi, DefaultFS: l.defaultFS, DiskMiB: l.diskMiB, Append: l.appendOnly})
}

func barWidth(w int) int { return min(max(w-4, 20), 100) }

// ── suggested layout ──────────────────────────────────────

type suggestScreen struct {
	env              layoutEnv
	pct, minPct, max int
	home, canHome    bool
	swapOn           bool
	swapMiB          int
	width            int
	onDone           func([]install.PartSpec) tea.Cmd
}

func newSuggest(env layoutEnv, onDone func([]install.PartSpec) tea.Cmd) *suggestScreen {
	s := &suggestScreen{env: env, width: 80, onDone: onDone}
	s.canHome = env.diskMiB >= 60*1024
	s.home = s.canHome
	s.minPct = min((20*1024*100+env.diskMiB-1)/max(env.diskMiB, 1), 90)       // root of at least 20 GiB
	s.max = max(s.minPct, (env.diskMiB-1024-10*1024)*100/max(env.diskMiB, 1)) // leave 10 GiB for /home
	s.max = min(s.max, 90)
	s.pct = min(max(install.SuggestedRootPercent(env.diskMiB), s.minPct), s.max)
	s.swapMiB = install.SuggestedSwapMiB(env.ramMiB, env.diskMiB)
	s.swapOn = s.swapMiB > 0
	if s.swapMiB == 0 {
		s.swapMiB = 2048
	}
	return s
}

func (s *suggestScreen) Init() tea.Cmd { return nil }

func (s *suggestScreen) specs() []install.PartSpec {
	swap := 0
	if s.swapOn {
		swap = s.swapMiB
	}
	return install.SuggestedLayout(s.env.esp(), s.pct, s.home, swap)
}

func (s *suggestScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		s.width = m.Width
	case tea.KeyMsg:
		switch m.String() {
		case "left":
			s.pct = max(s.pct-1, s.minPct)
		case "right":
			s.pct = min(s.pct+1, s.max)
		case "shift+left":
			s.pct = max(s.pct-5, s.minPct)
		case "shift+right":
			s.pct = min(s.pct+5, s.max)
		case "h":
			if s.canHome {
				s.home = !s.home
			}
		case "s":
			s.swapOn = !s.swapOn
		case "+", "=":
			s.swapMiB = min(s.swapMiB+1024, 64*1024)
		case "-":
			s.swapMiB = max(s.swapMiB-1024, 1024)
		case "enter":
			if _, err := s.env.resolve(s.specs()); err == nil {
				return s, s.onDone(s.specs())
			}
		}
	}
	return s, nil
}

func (s *suggestScreen) View() string {
	var b strings.Builder
	b.WriteString(header("disk layout"))
	fmt.Fprintf(&b, "%s  %s\n\n", s.env.disk, dimStyle.Render(s.env.caption()))
	parts, err := s.env.resolve(s.specs())
	if err != nil {
		b.WriteString(errStyle.Render(err.Error()) + "\n")
	} else {
		b.WriteString(renderBar(parts, s.env.diskMiB, barWidth(s.width)) + "\n\n")
		b.WriteString(legend(parts, s.env.diskMiB))
	}
	b.WriteString("\n")
	if s.home {
		const n = 30
		fill := (s.pct - s.minPct) * n / max(s.max-s.minPct, 1)
		b.WriteString(fmt.Sprintf("Root share  ◀ %s%s ▶  %d%%\n", curStyle.Render(strings.Repeat("━", fill)+"●"), dimStyle.Render(strings.Repeat("─", n-fill)), s.pct))
		b.WriteString(dimStyle.Render("/home takes the rest. ←/→ ±1%, shift+←/→ ±5%, h: no separate /home") + "\n")
	} else if s.canHome {
		b.WriteString(dimStyle.Render("Single root partition. h: add a separate /home") + "\n")
	} else {
		b.WriteString(dimStyle.Render("Not enough room for a separate /home: a single root partition.") + "\n")
	}
	if s.swapOn {
		b.WriteString(fmt.Sprintf("Swap partition: %s  %s\n", curStyle.Render(size(s.swapMiB)), dimStyle.Render(fmt.Sprintf("(RAM %s) s: remove, -/+: ±1 GiB. Equal to RAM allows hibernation.", size(s.env.ramMiB)))))
	} else {
		b.WriteString(dimStyle.Render("No swap partition. s: add one (the setup phase can also add zram)") + "\n")
	}
	return b.String() + "\n" + dimStyle.Render("enter accept · esc back · ctrl+c quit")
}

// ── custom layout editor ──────────────────────────────────

const (
	modeSize = iota // fixed size in MiB
	modePct         // percent of the disk
	modeRest        // the rest of the disk (last partition only)
)

type edRow struct {
	Mount, FS string
	Mode, Val int
}

type editorScreen struct {
	env    layoutEnv
	rows   []edRow
	cursor int
	width  int
	msg    string
	onDone func([]install.PartSpec) tea.Cmd
}

func newEditor(env layoutEnv, initial []install.PartSpec, onDone func([]install.PartSpec) tea.Cmd) *editorScreen {
	e := &editorScreen{env: env, width: 80, onDone: onDone}
	for _, s := range initial {
		r := edRow{Mount: s.Mount, FS: s.FS}
		switch {
		case s.SizeMiB > 0:
			r.Mode, r.Val = modeSize, s.SizeMiB
		case s.Percent > 0:
			r.Mode, r.Val = modePct, s.Percent
		default:
			r.Mode = modeRest
		}
		if r.FS == "" && r.Mount != "swap" && !(r.Mount == "/boot" && env.esp()) {
			r.FS = env.defaultFS
		}
		e.rows = append(e.rows, r)
	}
	return e
}

func (e *editorScreen) specs() []install.PartSpec {
	out := make([]install.PartSpec, len(e.rows))
	for i, r := range e.rows {
		s := install.PartSpec{Mount: r.Mount, FS: r.FS}
		switch r.Mode {
		case modeSize:
			s.SizeMiB = r.Val
		case modePct:
			s.Percent = r.Val
		}
		if r.Mount == "swap" || (r.Mount == "/boot" && e.env.esp()) {
			s.FS = ""
		}
		out[i] = s
	}
	return out
}

func (e *editorScreen) locked(i int) bool { return e.env.esp() && e.rows[i].Mount == "/boot" }

func (e *editorScreen) Init() tea.Cmd { return nil }

func (e *editorScreen) usedMounts(except int) map[string]bool {
	u := map[string]bool{}
	for i, r := range e.rows {
		if i != except {
			u[r.Mount] = true
		}
	}
	return u
}

func (e *editorScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		e.width = m.Width
	case tea.KeyMsg:
		e.msg = ""
		r := &e.rows[e.cursor]
		step := 1024
		if e.locked(e.cursor) {
			step = 256
		}
		switch m.String() {
		case "up":
			e.cursor = max(e.cursor-1, 0)
		case "down":
			e.cursor = min(e.cursor+1, len(e.rows)-1)
		case "left", "right", "shift+left", "shift+right":
			mult := 1
			if strings.HasPrefix(m.String(), "shift") {
				mult = 5
			}
			if strings.HasSuffix(m.String(), "left") {
				mult = -mult
			}
			switch r.Mode {
			case modeSize:
				r.Val = max(r.Val+mult*step, 256)
			case modePct:
				r.Val = min(max(r.Val+mult, 1), 100)
			}
		case "t":
			e.cycleMode()
		case "m":
			if e.locked(e.cursor) {
				e.msg = "the EFI partition must stay on /boot"
				break
			}
			used := e.usedMounts(e.cursor)
			start := 0
			for i, p := range install.MountPresets {
				if p == r.Mount {
					start = i
				}
			}
			for k := 1; k <= len(install.MountPresets); k++ {
				cand := install.MountPresets[(start+k)%len(install.MountPresets)]
				if !used[cand] || cand == "swap" {
					r.Mount = cand
					break
				}
			}
			if r.Mount == "swap" {
				r.FS = ""
			} else if r.FS == "" {
				r.FS = e.env.defaultFS
			}
		case "f":
			if r.Mount == "swap" || e.locked(e.cursor) {
				e.msg = "the file system is fixed for swap and the EFI partition"
				break
			}
			fs := install.FileSystems
			for i, f := range fs {
				if f == r.FS {
					r.FS = fs[(i+1)%len(fs)]
					break
				}
			}
		case "a":
			e.add()
		case "d":
			switch {
			case e.locked(e.cursor):
				e.msg = "the EFI partition cannot be removed"
			case len(e.rows) == 1:
				e.msg = "keep at least one partition"
			default:
				e.rows = append(e.rows[:e.cursor], e.rows[e.cursor+1:]...)
				e.cursor = min(e.cursor, len(e.rows)-1)
			}
		case "enter":
			// An invalid layout is already shown in red above the table.
			if _, err := e.env.resolve(e.specs()); err == nil {
				return e, e.onDone(e.specs())
			}
		}
	}
	return e, nil
}

// cycleMode rotates size → percent → rest (rest only on the last row).
func (e *editorScreen) cycleMode() {
	r := &e.rows[e.cursor]
	last := e.cursor == len(e.rows)-1
	disk := max(e.env.diskMiB, 1)
	switch r.Mode {
	case modeSize:
		r.Mode, r.Val = modePct, min(max(r.Val*100/disk, 1), 100)
	case modePct:
		if last {
			r.Mode, r.Val = modeRest, 0
		} else {
			r.Mode, r.Val = modeSize, max(r.Val*disk/100/1024*1024, 1024)
		}
	default:
		r.Mode, r.Val = modeSize, 10*1024
	}
}

func (e *editorScreen) add() {
	used := e.usedMounts(-1)
	mount := "swap"
	for _, p := range install.MountPresets {
		if !used[p] {
			mount = p
			break
		}
	}
	row := edRow{Mount: mount, Mode: modeSize, Val: 10 * 1024}
	if mount != "swap" {
		row.FS = e.env.defaultFS
	} else {
		row.Val = 4 * 1024
	}
	at := len(e.rows)
	if e.rows[at-1].Mode == modeRest {
		at-- // keep the "rest" partition last
	}
	e.rows = append(e.rows[:at], append([]edRow{row}, e.rows[at:]...)...)
	e.cursor = at
}

func (e *editorScreen) View() string {
	var b strings.Builder
	b.WriteString(header("custom disk layout"))
	fmt.Fprintf(&b, "%s  %s\n\n", e.env.disk, dimStyle.Render(e.env.caption()))
	parts, err := e.env.resolve(e.specs())
	if err == nil {
		b.WriteString(renderBar(parts, e.env.diskMiB, barWidth(e.width)) + "\n\n")
	} else {
		b.WriteString(errStyle.Render(err.Error()) + "\n\n")
	}
	b.WriteString(dimStyle.Render(fmt.Sprintf("   %-8s %-7s %s", "MOUNT", "FS", "SIZE")) + "\n")
	for i, r := range e.rows {
		fs := r.FS
		switch {
		case r.Mount == "swap":
			fs = "swap"
		case e.locked(i):
			fs = "vfat"
		}
		sz := ""
		switch r.Mode {
		case modeSize:
			sz = size(r.Val)
		case modePct:
			sz = fmt.Sprintf("%d%% of the disk", r.Val)
		default:
			sz = "the rest"
		}
		if err == nil && r.Mode != modeSize {
			idx := i
			if !e.env.uefi && !e.env.appendOnly {
				idx++ // the BIOS boot partition comes first
			}
			sz += dimStyle.Render(fmt.Sprintf("  = %s", size(parts[idx].SizeMiB)))
		}
		line := fmt.Sprintf("%-8s %-7s %s", r.Mount, fs, sz)
		if i == e.cursor {
			line = curStyle.Render("› ") + curStyle.Render(fmt.Sprintf("%-8s %-7s ", r.Mount, fs)) + sz
		} else {
			line = "  " + line
		}
		b.WriteString(line + "\n")
	}
	if e.msg != "" {
		b.WriteString("\n" + warnStyle.Render(e.msg) + "\n")
	}
	return b.String() + "\n" + dimStyle.Render("↑/↓ select · ←/→ size (shift ×5) · t size mode · m mount · f file system · a add · d delete") + "\n" +
		dimStyle.Render("enter accept · esc back · ctrl+c quit")
}
