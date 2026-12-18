package ui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/STR4NG3R/my-setup-arch/internal/install"
	"github.com/STR4NG3R/my-setup-arch/internal/kbdpreview"
	"github.com/STR4NG3R/my-setup-arch/internal/keymap"
	"github.com/STR4NG3R/my-setup-arch/internal/sysinfo"
)

// stage is one step of the wizard. skip is evaluated each time the stage is
// about to be shown; task stages are not revisited when going back.
type stage struct {
	id    string
	task  bool
	skip  func(*wizard) bool
	build func(*wizard) screen
}

type wizard struct {
	ctx       context.Context
	cfg       install.Config
	info      sysinfo.Info
	stages    []stage
	idx       int
	cur       screen
	w, h      int
	cancelled bool
	finished  bool

	// transient state shared between stages
	online     bool
	wifiDev    string
	ssid       string
	security   string
	pass       string
	passRoot   int // 0 lock, 1 same, 2 other
	pw1        string
	kernelsSet bool
	layoutKind string // "suggested", "custom", "alongside" or "manual"
	diskMiB    int
	layoutMiB  int // space the layout is resolved in: the disk, or the free region
	others     []install.OtherOS
	espOnDisk  string
}

// RunWizard asks every installation question and returns the Config. ok is
// false if the user cancelled.
func RunWizard(ctx context.Context, info sysinfo.Info, initial install.Config) (install.Config, bool, error) {
	w := &wizard{ctx: ctx, cfg: initial, info: info}
	w.cfg.Defaults()
	if w.cfg.Hostname == "" {
		w.cfg.Hostname = "archlinux"
	}
	if w.cfg.Keymap == "" {
		w.cfg.Keymap = "us"
	}
	w.stages = w.buildStages()
	w.idx = -1
	res, err := tea.NewProgram(w, tea.WithAltScreen()).Run()
	if err != nil {
		return initial, false, err
	}
	fw := res.(*wizard)
	return fw.cfg, fw.finished && !fw.cancelled, nil
}

func (w *wizard) Init() tea.Cmd { return next }

func (w *wizard) find(id string) int {
	for i, s := range w.stages {
		if s.id == id {
			return i
		}
	}
	return -1
}

// show moves to stage i, then to the first non-skipped stage in dir (+1/-1).
func (w *wizard) show(i, dir int) tea.Cmd {
	for i >= 0 && i < len(w.stages) {
		s := w.stages[i]
		if dir < 0 && s.task || s.skip != nil && s.skip(w) {
			i += dir
			continue
		}
		w.idx = i
		w.cur = s.build(w)
		return tea.Batch(w.cur.Init(), func() tea.Msg { return tea.WindowSizeMsg{Width: w.w, Height: w.h} })
	}
	if i >= len(w.stages) {
		w.finished = true
		return tea.Quit
	}
	return nil // already at the first stage
}

func (w *wizard) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			w.w, w.h = msg.Width, msg.Height
		}
	case nextMsg:
		return w, w.show(w.idx+1, +1)
	case backMsg:
		return w, w.show(w.idx-1, -1)
	case jumpMsg:
		return w, w.show(w.find(msg.id), +1)
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			w.cancelled = true
			return w, tea.Quit
		case "esc":
			return w, func() tea.Msg { return backMsg{} }
		}
	}
	if w.cur == nil {
		return w, nil
	}
	var c tea.Cmd
	w.cur, c = w.cur.Update(msg)
	return w, c
}

func (w *wizard) View() string {
	if w.cur == nil {
		return ""
	}
	return w.cur.View()
}

func goNext() tea.Cmd { return next }

func (w *wizard) buildStages() []stage {
	always := func(*wizard) bool { return false }
	offline := func(w *wizard) bool { return w.online }
	manual := func(w *wizard) bool { return w.cfg.Mode != install.ModeManual }
	return []stage{
		{id: "welcome", skip: always, build: func(w *wizard) screen {
			boot := "BIOS"
			if w.info.UEFI {
				boot = "UEFI"
			}
			body := fmt.Sprintf("Arch Linux installer with Hyprland.\n\nBoot mode: %s\nCPU: %s\n\n", boot, orDash(w.info.CPUModel)) +
				"I will ask about: keyboard, network, time zone, language, disk and user.\n" +
				"Nothing is written to the disk until the final confirmation."
			return &messageScreen{title: "welcome", body: body, onEnter: goNext}
		}},
		{id: "keymap", build: func(w *wizard) screen {
			kb := newKeyboardPanel(w.ctx)
			if w.cfg.XKBLayout != "" { // coming back: keep the chosen variant
				kb.wantVariant = w.cfg.XKBVariant
			}
			p := newLoadingPicker("keyboard", "Pick your layout (↑/↓) and its variant (←/→). Tab lets you try it.", w.cfg.Keymap,
				func() ([]item, error) { return keymapItems(install.Keymaps(w.ctx)) },
				func(it item) tea.Cmd {
					w.cfg.Keymap = it.Value
					w.cfg.XKBLayout, w.cfg.XKBVariant = kb.Selection()
					return func() tea.Msg { install.LoadKeys(w.ctx, it.Value); return next() }
				})
			return p.withPanel(kb)
		}},
		{id: "netcheck", task: true, build: func(w *wizard) screen {
			return &taskScreen{title: "network", label: "Checking the Internet connection…",
				run: func() error {
					w.online = install.Online(w.ctx)
					return nil
				}, onDone: func(error) tea.Cmd { return goNext() }}
		}},
		{id: "nonet", skip: func(w *wizard) bool { return w.online || len(install.WifiDevices()) > 0 }, build: func(w *wizard) screen {
			return &messageScreen{title: "network", body: warnStyle.Render("No Internet and no WiFi adapter detected.") +
				"\nPlug in an Ethernet cable and press Enter to retry.",
				onEnter: func() tea.Cmd { return func() tea.Msg { return jumpMsg{"netcheck"} } }}
		}},
		{id: "wifidev", skip: func(w *wizard) bool {
			d := install.WifiDevices()
			if len(d) == 1 {
				w.wifiDev = d[0]
			}
			return w.online || len(d) <= 1
		}, build: func(w *wizard) screen {
			var items []item
			for _, d := range install.WifiDevices() {
				items = append(items, item{Label: d, Value: d})
			}
			return newPicker("wifi", "Wireless interface.", items, func(it item) tea.Cmd { w.wifiDev = it.Value; return goNext() })
		}},
		{id: "wifinets", skip: offline, build: func(w *wizard) screen {
			return newLoadingPicker("wifi", "No Internet. Pick your network (scanning…).", "",
				func() ([]item, error) {
					nets, err := install.WifiScan(w.ctx, w.wifiDev)
					if err != nil {
						return nil, err
					}
					var items []item
					for _, n := range nets {
						d := ""
						if n.Security == "8021x" {
							d = "Enterprise (802.1X) networks are not supported by this installer."
						}
						items = append(items, item{Label: fmt.Sprintf("%-32s %-6s %s", n.SSID, n.Security, n.Signal), Value: n.SSID + "\x00" + n.Security, Desc: d, Disabled: n.Security == "8021x"})
					}
					return items, nil
				},
				func(it item) tea.Cmd {
					w.ssid, w.security, _ = strings.Cut(it.Value, "\x00")
					return goNext()
				})
		}},
		{id: "wifipass", skip: func(w *wizard) bool { return w.online || w.security == "open" }, build: func(w *wizard) screen {
			return newInput("wifi", "Password for "+w.ssid+":", "", "", true, func(s string) error {
				if len(s) < 8 {
					return errors.New("WPA passwords need 8 to 63 characters")
				}
				return nil
			}, func(s string) tea.Cmd { w.pass = s; return goNext() })
		}},
		{id: "wificonn", task: true, skip: offline, build: func(w *wizard) screen {
			return &taskScreen{title: "wifi", label: "Connecting to " + w.ssid + "…",
				run: func() error {
					if err := install.WifiConnect(w.ctx, w.wifiDev, w.ssid, w.pass); err != nil {
						return err
					}
					w.online = true
					w.cfg.WifiSSID, w.cfg.WifiPass = w.ssid, w.pass
					return nil
				},
				onDone: func(err error) tea.Cmd {
					if err != nil {
						return func() tea.Msg { return jumpMsg{"wifinets"} }
					}
					return goNext()
				}}
		}},
		{id: "timezone", build: func(w *wizard) screen {
			return newLoadingPicker("time zone", "Type to filter (for example \"mexico\").", w.cfg.Timezone,
				func() ([]item, error) { return listItems(install.Timezones(w.ctx)) },
				func(it item) tea.Cmd { w.cfg.Timezone = it.Value; return goNext() }).withPanel(&tzPanel{})
		}},
		{id: "optimized", skip: func(w *wizard) bool { return !w.info.V3 }, build: func(w *wizard) screen {
			return newPicker("packages", "Your CPU supports x86-64-v3, so optimized packages are available.", []item{
				{Label: "Optimized packages and CachyOS kernels (suggested)", Value: "yes",
					Desc: "Adds the CachyOS repos right after the base install and upgrades everything to x86-64-v3/v4 builds, before the kernels are installed."},
				{Label: "Standard Arch packages", Value: "no", Desc: "Only the official Arch repositories."},
			}, func(it item) tea.Cmd { w.cfg.CachyOS = it.Value == "yes"; return goNext() })
		}},
		{id: "locale", build: func(w *wizard) screen {
			return newLoadingPicker("language", "System language and region (locale).", w.cfg.Locale,
				func() ([]item, error) { return listItems(install.Locales()) },
				func(it item) tea.Cmd { w.cfg.Locale = it.Value; return goNext() })
		}},
		{id: "hostname", build: func(w *wizard) screen {
			return newInput("hostname", "Hostname:", "Letters, digits and hyphens.", w.cfg.Hostname, false,
				func(s string) error {
					c := w.cfg
					c.Hostname = s
					return fieldErr(c.Validate(w.info.UEFI), "hostname")
				}, func(s string) tea.Cmd { w.cfg.Hostname = s; return goNext() })
		}},
		{id: "disk", build: func(w *wizard) screen {
			return newLoadingPicker("disk", "Target disk. Disks in use (including the install USB) cannot be selected.", w.cfg.Disk,
				func() ([]item, error) {
					disks, err := install.ListDisks(w.ctx)
					if err != nil {
						return nil, err
					}
					var items []item
					for _, d := range disks {
						it := item{Label: d.Label(), Value: d.Path, Disabled: d.Live, Data: d.MiB()}
						if d.Live {
							it.Desc = "In use: " + strings.Join(d.Mounted, ", ")
						}
						items = append(items, it)
					}
					if len(items) == 0 {
						return nil, errors.New("no disks found")
					}
					return items, nil
				},
				func(it item) tea.Cmd { w.cfg.Disk, w.diskMiB = it.Value, it.Data; return goNext() })
		}},
		{id: "detect", task: true, build: func(w *wizard) screen {
			return &taskScreen{title: "disks", label: "Looking for other operating systems…",
				run: func() error {
					w.others, w.espOnDisk = nil, ""
					disks, others, err := install.DetectAll(w.ctx)
					if err != nil {
						return nil // not fatal: the install can go on without the hint
					}
					w.others = others
					if d, ok := install.FindDisk(disks, w.cfg.Disk); ok {
						w.espOnDisk, _ = install.ESPOn(d)
					}
					return nil
				}, onDone: func(error) tea.Cmd { return goNext() }}
		}},
		{id: "mode", build: func(w *wizard) screen {
			here := install.OnDisk(w.others, w.cfg.Disk)
			elsewhere := install.OffDisk(w.others, w.cfg.Disk)
			hint := "Disk: " + w.cfg.Disk + "  (" + size(w.diskMiB) + ")"
			if len(here) > 0 {
				hint += "\nFound on this disk: " + osList(here)
			}
			if len(elsewhere) > 0 {
				hint += "\nFound on other disks: " + osList(elsewhere) + " (GRUB will list them)"
			}
			erase := ""
			if len(here) > 0 {
				erase = " ERASES " + osList(here) + "."
			}
			var items []item
			if w.info.UEFI && len(here) > 0 && w.espOnDisk != "" {
				items = append(items, item{Label: "Install alongside (recommended: dual boot)", Value: "alongside",
					Desc: "Uses the free space of the disk and keeps " + osList(here) + ". Reuses the EFI partition " + w.espOnDisk + ". Shrink the other system first if there is no free space."})
			}
			items = append(items,
				item{Label: "Suggested layout", Value: "suggested",
					Desc: "Erases the disk." + erase + " Creates " + efiOrBios(w.info.UEFI) + ", swap, a root partition and /home, sized by percentage, with a graphical preview."},
				item{Label: "Custom layout", Value: "custom",
					Desc: "Erases the disk." + erase + " Graphical editor: add partitions and swap, pick mount points, file systems and sizes."},
				item{Label: "Manual (cfdisk)", Value: install.ModeManual,
					Desc: "Keeps existing partitions: for dual boot or disks with data. Only the root partition you pick is formatted; a kept EFI partition is mounted on /efi."})
			return newPicker("partitioning", hint, items, func(it item) tea.Cmd {
				w.layoutKind = it.Value
				w.cfg.Mode, w.cfg.WipeOthers, w.cfg.FormatEFI, w.cfg.EFIPart = install.ModeWipe, false, false, ""
				switch it.Value {
				case install.ModeManual:
					w.cfg.Mode = install.ModeManual
				case "alongside":
					w.cfg.Mode, w.cfg.EFIPart = install.ModeAlongside, w.espOnDisk
				}
				w.cfg.Layout = nil
				return goNext()
			})
		}},
		{id: "cfdisk", task: true, skip: manual, build: func(w *wizard) screen {
			return &execScreen{title: "manual partitioning", cmd: exec.Command("cfdisk", w.cfg.Disk)}
		}},
		{id: "rootpart", skip: manual, build: func(w *wizard) screen {
			return newLoadingPicker("root partition", "It will be FORMATTED. At least 20 GB recommended.", w.cfg.RootPart,
				func() ([]item, error) { return w.partItems() },
				func(it item) tea.Cmd { w.cfg.RootPart = it.Value; return goNext() })
		}},
		{id: "efipart", skip: func(w *wizard) bool { return manual(w) || !w.info.UEFI }, build: func(w *wizard) screen {
			return newLoadingPicker("EFI partition", "EFI system partition (FAT32, type \"EFI System\").", w.cfg.EFIPart,
				func() ([]item, error) { return w.partItems() },
				func(it item) tea.Cmd { w.cfg.EFIPart = it.Value; return goNext() })
		}},
		{id: "efifmt", skip: func(w *wizard) bool { return manual(w) || !w.info.UEFI }, build: func(w *wizard) screen {
			return newPicker("EFI partition", "Format "+w.cfg.EFIPart+"?", []item{
				{Label: "No, keep it (required if another system is installed)", Value: "no"},
				{Label: "Yes, format it (any bootloaders it contains are lost)", Value: "yes"},
			}, func(it item) tea.Cmd { w.cfg.FormatEFI = it.Value == "yes"; return goNext() })
		}},
		{id: "fs", build: func(w *wizard) screen {
			return newPicker("file system", "Default file system (the custom layout editor can change it per partition).", []item{
				{Label: "ext4", Value: "ext4", Desc: "Simple and well tested. A good default."},
				{Label: "btrfs", Value: "btrfs", Desc: "@ and @home subvolumes, zstd compression. Enables snapshots."},
				{Label: "xfs", Value: "xfs", Desc: "High performance with large files and parallel I/O. Cannot be shrunk."},
				{Label: "f2fs", Value: "f2fs", Disabled: !w.info.UEFI,
					Desc: "Designed for flash storage (SSD, NVMe, eMMC). UEFI only: GRUB boots from the EFI partition."},
			}, func(it item) tea.Cmd { w.cfg.FS = it.Value; return goNext() })
		}},
		{id: "layout", skip: func(w *wizard) bool { return w.cfg.Mode == install.ModeManual }, build: func(w *wizard) screen {
			env := layoutEnv{disk: w.cfg.Disk, diskMiB: w.diskMiB, uefi: w.info.UEFI, defaultFS: w.cfg.FS, ramMiB: w.info.RAMMiB}
			w.layoutMiB = w.diskMiB
			if w.layoutKind == "alongside" {
				region, err := install.LargestFree(w.ctx, w.cfg.Disk)
				if err != nil || region.SizeMiB < 20*1024 {
					have := "none"
					if err == nil {
						have = size(region.SizeMiB)
					}
					return &messageScreen{title: "free space", body: warnStyle.Render("Not enough free space on "+w.cfg.Disk+" (have "+have+", need at least 20 GiB).") +
						"\n\nShrink the other system's partition first (for Windows: Disk Management > Shrink Volume),\nor pick another partitioning mode.",
						onEnter: func() tea.Cmd { return func() tea.Msg { return jumpMsg{"mode"} } }}
				}
				env.diskMiB, env.appendOnly = region.SizeMiB, true
				w.layoutMiB = region.SizeMiB
			}
			done := func(specs []install.PartSpec) tea.Cmd { w.cfg.Layout = specs; return goNext() }
			if w.layoutKind == "custom" {
				start := w.cfg.Layout
				if len(start) == 0 {
					start = install.SuggestedLayout(env.esp(), install.SuggestedRootPercent(env.diskMiB), env.diskMiB >= 60*1024,
						install.SuggestedSwapMiB(env.ramMiB, env.diskMiB))
				}
				return newEditor(env, start, done)
			}
			return newSuggest(env, done)
		}},
		{id: "kernel", build: func(w *wizard) screen {
			items := []item{
				{Label: "linux", Value: "linux", Desc: "Stable Arch kernel."},
				{Label: "linux-lts", Value: "linux-lts", Desc: "Long-term support; steadier with third-party drivers."},
				{Label: "linux-zen", Value: "linux-zen", Desc: "Desktop-oriented tuning."},
			}
			pre := map[string]bool{"linux": true}
			if w.cfg.CachyOS {
				items = append([]item{
					{Label: "linux-cachyos (suggested)", Value: "linux-cachyos", Desc: "CachyOS kernel: BORE scheduler, tuned for desktop."},
					{Label: "linux-cachyos-lts", Value: "linux-cachyos-lts", Desc: "CachyOS long-term support kernel."},
				}, items...)
				pre = map[string]bool{"linux-cachyos": true, "linux": true}
			}
			// Keep the current choice when coming back to this screen.
			if len(w.cfg.Kernels) > 0 && w.kernelsSet {
				pre = map[string]bool{}
				for _, k := range w.cfg.Kernels {
					pre[k] = true
				}
			}
			return newMulti("kernels", "Pick one or more kernels. Install a second one as a fallback.", items, pre,
				func(sel []string) tea.Cmd {
					w.cfg.Kernels, w.kernelsSet = sel, true
					return goNext()
				})
		}},
		{id: "kernelorder", skip: func(w *wizard) bool { return len(w.cfg.Kernels) < 2 }, build: func(w *wizard) screen {
			items := make([]item, len(w.cfg.Kernels))
			for i, k := range w.cfg.Kernels {
				items[i] = item{Label: k, Value: k}
			}
			return newOrder("boot order", "The first kernel boots by default and is listed first in GRUB. GRUB lists the others in its own order.", items,
				func(o []string) tea.Cmd { w.cfg.Kernels = o; return goNext() })
		}},
		{id: "user", build: func(w *wizard) screen {
			return newInput("user", "Username:", "Lowercase letters, digits, \"_\" and \"-\". It will have sudo.", w.cfg.User, false,
				func(s string) error {
					c := w.cfg
					c.User = s
					return fieldErr(c.Validate(w.info.UEFI), "username")
				}, func(s string) tea.Cmd { w.cfg.User = s; return goNext() })
		}},
		{id: "pass1", build: func(w *wizard) screen {
			return newInput("password", "Password for "+w.cfg.User+":", "", "", true,
				func(s string) error {
					if s == "" {
						return errors.New("cannot be empty")
					}
					return nil
				}, func(s string) tea.Cmd { w.pw1 = s; return goNext() })
		}},
		{id: "pass2", build: func(w *wizard) screen {
			return newInput("password", "Repeat the password:", "", "", true,
				func(s string) error {
					if s != w.pw1 {
						return errors.New("passwords do not match")
					}
					return nil
				}, func(s string) tea.Cmd { w.cfg.Password = s; return goNext() })
		}},
		{id: "rootpw", build: func(w *wizard) screen {
			return newPicker("root", "", []item{
				{Label: "Lock the root account (recommended: use sudo)", Value: "0"},
				{Label: "Use the same password as the user", Value: "1"},
				{Label: "Set a different root password", Value: "2"},
			}, func(it item) tea.Cmd {
				w.passRoot = int(it.Value[0] - '0')
				switch w.passRoot {
				case 0:
					w.cfg.RootPassword = ""
				case 1:
					w.cfg.RootPassword = w.cfg.Password
				}
				return goNext()
			})
		}},
		{id: "rootpw2", skip: func(w *wizard) bool { return w.passRoot != 2 }, build: func(w *wizard) screen {
			return newInput("root", "Root password:", "", "", true,
				func(s string) error {
					if s == "" {
						return errors.New("cannot be empty")
					}
					return nil
				}, func(s string) tea.Cmd { w.cfg.RootPassword = s; return goNext() })
		}},
		{id: "review", build: func(w *wizard) screen {
			target := w.cfg.Disk
			if w.cfg.Mode == install.ModeManual {
				target = w.cfg.RootPart
			}
			victims := install.OnDisk(w.others, w.cfg.Disk)
			destroy := w.cfg.Mode == install.ModeWipe && len(victims) > 0
			if destroy {
				target = "erase " + w.cfg.Disk // a stronger phrase than the device name
			}
			if err := w.cfg.Validate(w.info.UEFI); err != nil {
				return &messageScreen{title: "review", body: errStyle.Render("Invalid configuration:\n" + err.Error()),
					onEnter: func() tea.Cmd { return func() tea.Msg { return jumpMsg{"keymap"} } }}
			}
			cs := newConfirm("review", w.summary(), target, func() tea.Cmd {
				w.cfg.WipeOthers = destroy
				return goNext()
			})
			if w.cfg.Mode == install.ModeAlongside {
				cs.prompt = "This changes the partition table (existing partitions are kept). Type %q to continue:"
			}
			return cs
		}},
	}
}

func (w *wizard) partItems() ([]item, error) {
	disks, err := install.ListDisks(w.ctx)
	if err != nil {
		return nil, err
	}
	d, ok := install.FindDisk(disks, w.cfg.Disk)
	if !ok || len(d.Parts) == 0 {
		return nil, errors.New("the disk has no partitions: go back and create them with cfdisk")
	}
	var items []item
	for _, p := range d.Parts {
		items = append(items, item{Label: fmt.Sprintf("%-18s %8s  %-8s %s", p.Path, p.Size, orDash(p.FSType), p.Label), Value: p.Path})
	}
	return items, nil
}

func (w *wizard) summary() string {
	c := w.cfg
	var b strings.Builder
	row := func(k, v string) { fmt.Fprintf(&b, "  %s %s\n", dimStyle.Render(fmt.Sprintf("%-12s", k)), v) }
	row("Keyboard", keyboardLabel(c.Keymap)+variantLabel(c))
	row("Time zone", c.Timezone)
	row("Language", c.Locale)
	row("Hostname", c.Hostname)
	row("User", c.User+" (sudo)")
	row("Root", map[bool]string{true: "locked", false: "with a password"}[c.RootPassword == ""])
	row("Packages", map[bool]string{true: "CachyOS optimized (x86-64-v3/v4)", false: "standard Arch"}[c.CachyOS])
	row("Kernels", kernelSummary(c.Kernels))
	row("Extras", "desktops, AI and multimedia: picked on the next screen, while the base installs")
	row("File system", c.FS)
	if c.WifiSSID != "" {
		row("WiFi", c.WifiSSID+" (will be copied to the system)")
	}
	b.WriteString("\n")
	if c.Mode == install.ModeWipe {
		b.WriteString(errStyle.Render(fmt.Sprintf("  The WHOLE disk %s will be ERASED.", c.Disk)) + "\n\n")
		if victims := install.OnDisk(w.others, c.Disk); len(victims) > 0 {
			b.WriteString(errStyle.Render("  This DESTROYS: "+osList(victims)) + "\n")
		}
		b.WriteString("\n")
		w.writeLayout(&b, c, false)
	} else if c.Mode == install.ModeAlongside {
		b.WriteString(okStyle.Render("  Nothing that exists is erased: ") + osList(install.OnDisk(w.others, c.Disk)) + " stays.\n")
		b.WriteString(fmt.Sprintf("  New partitions go in %s of free space; EFI partition %s is reused on /efi.\n\n", size(w.layoutMiB), c.EFIPart))
		w.writeLayout(&b, c, true)
	} else {
		b.WriteString(warnStyle.Render(fmt.Sprintf("  %s will be formatted (root).", c.RootPart)))
		if w.info.UEFI {
			b.WriteString(fmt.Sprintf("\n  EFI: %s (%s)", c.EFIPart, map[bool]string{true: "will be formatted", false: "kept"}[c.FormatEFI]))
		}
	}
	return b.String()
}

func listItems(l []string, err error) ([]item, error) {
	if err != nil {
		return nil, err
	}
	items := make([]item, len(l))
	for i, s := range l {
		items[i] = item{Label: s, Value: s}
	}
	return items, nil
}

func efiOrBios(uefi bool) string {
	if uefi {
		return "a 1 GiB EFI partition"
	}
	return "a 1 MiB BIOS boot partition"
}

// fieldErr keeps only the Validate message that mentions key.
func fieldErr(err error, key string) error {
	if err == nil {
		return nil
	}
	for _, line := range strings.Split(err.Error(), "\n") {
		if strings.Contains(line, key) {
			return errors.New(line)
		}
	}
	return nil
}

// keymapItems turns the console keymaps into pickable items: well-known ones
// get a plain name and come first, the rest follow under their raw code.
func keymapItems(codes []string, err error) ([]item, error) {
	if err != nil {
		return nil, err
	}
	var known, other []item
	for _, c := range codes {
		if n, ok := keymap.Name(c); ok {
			known = append(known, item{Label: n, Value: c, Desc: "Console keymap: " + c})
		} else {
			other = append(other, item{Label: c, Value: c, Desc: "Console keymap: " + c})
		}
	}
	sort.SliceStable(known, func(i, j int) bool { return known[i].Label < known[j].Label })
	return append(known, other...), nil
}

func keyboardLabel(code string) string {
	if n, ok := keymap.Name(code); ok {
		return n + " (" + code + ")"
	}
	return code
}

func kernelSummary(ks []string) string {
	if len(ks) == 1 {
		return ks[0]
	}
	parts := make([]string, len(ks))
	for i, k := range ks {
		parts[i] = fmt.Sprintf("%d. %s", i+1, k)
	}
	return strings.Join(parts, "  ") + " (first boots by default)"
}

// writeLayout draws the bar and legend of the planned partitions.
func (w *wizard) writeLayout(b *strings.Builder, c install.Config, appendMode bool) {
	total := w.diskMiB
	if appendMode {
		total = w.layoutMiB
	}
	parts, err := install.ResolveLayout(c.Layout, install.LayoutOpts{Disk: c.Disk, UEFI: w.info.UEFI, DefaultFS: c.FS, DiskMiB: total, Append: appendMode})
	if err != nil {
		return
	}
	b.WriteString("  " + renderBar(parts, total, min(max(w.w-8, 20), 90)) + "\n")
	for _, l := range strings.Split(strings.TrimRight(legend(parts, total), "\n"), "\n") {
		b.WriteString("  " + l + "\n")
	}
}

func osList(l []install.OtherOS) string {
	s := make([]string, len(l))
	for i, o := range l {
		s[i] = o.String()
	}
	return strings.Join(s, ", ")
}

func variantLabel(c install.Config) string {
	if c.XKBVariant == "" {
		return ""
	}
	for _, v := range kbdpreview.Variants(c.XKBLayout) {
		if v.Name == c.XKBVariant {
			return " · " + v.Desc
		}
	}
	return " · " + c.XKBLayout + " " + c.XKBVariant
}
