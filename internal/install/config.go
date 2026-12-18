// Package install implements the live-ISO phase: network, keyboard/locale/
// timezone, partitioning, base system, bootloader and user creation.
package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/STR4NG3R/my-setup-arch/internal/cachyos"
	"github.com/STR4NG3R/my-setup-arch/internal/keymap"
	"os"
	"regexp"
	"strings"
)

// Modes and choices.
const (
	ModeWipe   = "wipe"   // erase the whole disk (GPT: EFI/BIOS-boot + root)
	ModeManual = "manual" // user partitions with cfdisk and picks root/EFI
	// ModeAlongside adds partitions in the free space of a disk that already
	// holds another system (dual boot), reusing its EFI partition. UEFI only.
	ModeAlongside = "alongside"
)

var (
	FileSystems = []string{"ext4", "btrfs", "xfs", "f2fs"}
	Kernels     = []string{"linux", "linux-lts", "linux-zen", "linux-cachyos", "linux-cachyos-lts"}

	userRe     = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	hostRe     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	tokenRe    = regexp.MustCompile(`^[A-Za-z0-9._/+@-]+$`)
	devRe      = regexp.MustCompile(`^/dev/[A-Za-z0-9._/-]+$`)
	reservedUs = map[string]bool{"root": true, "daemon": true, "bin": true, "sys": true, "nobody": true}
)

// Config is everything the installer needs. It can be loaded from JSON for
// unattended installs (the file then contains passwords: protect it).
type Config struct {
	Keymap string `json:"keymap"` // console keymap, e.g. "la-latin1"
	// XKB layout and variant for the desktops (Hyprland, X11/Wayland login
	// screens). Empty means: derived from Keymap.
	XKBLayout  string `json:"xkb_layout,omitempty"`
	XKBVariant string `json:"xkb_variant,omitempty"`
	Timezone   string `json:"timezone"` // e.g. "America/Mexico_City"
	Locale     string `json:"locale"`   // e.g. "es_MX.UTF-8"
	Hostname   string `json:"hostname"`

	Disk      string `json:"disk"` // e.g. /dev/nvme0n1
	Mode      string `json:"mode"`
	RootPart  string `json:"root_part"` // manual mode
	EFIPart   string `json:"efi_part"`  // manual mode, UEFI only
	FormatEFI bool   `json:"format_efi"`
	// WipeOthers acknowledges that wipe mode will destroy the systems found on
	// the disk; without it the install refuses to erase a disk with a system.
	WipeOthers bool `json:"wipe_other_systems"`
	// Layout describes the partitions to create in wipe mode. Empty means the
	// minimal layout (ESP + root). See PartSpec.
	Layout []PartSpec `json:"layout,omitempty"`
	FS     string     `json:"fs"`
	// Kernels in boot-priority order: the first one is the GRUB default and
	// is listed first in the menu.
	Kernels []string `json:"kernels"`
	// CachyOS adds the CachyOS repos (optimized x86-64-v3/v4 packages) before
	// the kernel is chosen; required by the linux-cachyos* kernels.
	CachyOS bool `json:"cachyos"`
	// Extras are the optional components (IDs from packages/extras, e.g.
	// "desktop/kde", "players/mpv", "ai/ollama") installed after the base.
	Extras []string `json:"extras,omitempty"`
	// Desktop is the older way to ask for Hyprland: "hyprland" (start it from
	// a console) or "hyprland-greetd". It is turned into Extras.
	Desktop string `json:"desktop,omitempty"`

	User         string `json:"user"`
	Password     string `json:"password"`
	RootPassword string `json:"root_password"` // empty = root account locked

	WifiSSID string `json:"wifi_ssid"` // copied to NetworkManager if set
	WifiPass string `json:"wifi_pass"`
}

// Desktop choices for Config.Desktop.
const (
	DesktopHyprland = "hyprland"
	DesktopGreetd   = "hyprland-greetd"
)

// LoadConfig reads a JSON config file.
func LoadConfig(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Defaults fills empty optional fields.
func (c *Config) Defaults() {
	if c.Mode == "" {
		c.Mode = ModeWipe
	}
	if c.FS == "" {
		c.FS = "ext4"
	}
	if len(c.Kernels) == 0 {
		c.Kernels = []string{"linux"}
	}
	if c.XKBLayout == "" && c.Keymap != "" {
		c.XKBLayout, c.XKBVariant = keymap.XKB(c.Keymap)
	}
	if c.Desktop != "" && len(c.Extras) == 0 {
		c.Extras = []string{"desktop/hyprland"}
		if c.Desktop == DesktopHyprland {
			c.Extras = append(c.Extras, "login/console")
		}
	}
}

// Validate checks every field that ends up in a command line or a file.
func (c Config) Validate(uefi bool) error {
	var errs []error
	chk := func(ok bool, msg string) {
		if !ok {
			errs = append(errs, errors.New(msg))
		}
	}
	chk(tokenRe.MatchString(c.Keymap), "invalid keyboard layout")
	chk(c.XKBLayout == "" || tokenRe.MatchString(c.XKBLayout), "invalid keyboard layout (xkb_layout)")
	chk(c.XKBVariant == "" || tokenRe.MatchString(c.XKBVariant), "invalid keyboard variant (xkb_variant)")
	chk(tokenRe.MatchString(c.Timezone), "invalid time zone")
	chk(tokenRe.MatchString(c.Locale), "invalid language (locale)")
	chk(hostRe.MatchString(c.Hostname), "invalid hostname (letters, digits and hyphens)")
	chk(userRe.MatchString(c.User) && !reservedUs[c.User], "invalid username (lowercase letters, digits, _ and -; max 32)")
	chk(c.Password != "" && !strings.ContainsAny(c.Password, "\r\n"), "password is empty or contains a line break")
	chk(!strings.ContainsAny(c.RootPassword, "\r\n"), "root password contains a line break")
	chk(devRe.MatchString(c.Disk), "invalid disk")
	chk(c.Mode == ModeWipe || c.Mode == ModeManual || c.Mode == ModeAlongside, "invalid partitioning mode")
	chk(contains(FileSystems, c.FS), "invalid file system")
	chk(c.FS != "f2fs" || uefi, "f2fs needs UEFI: GRUB must read the kernel from the EFI partition")
	chk(c.Desktop == "" || c.Desktop == DesktopHyprland || c.Desktop == DesktopGreetd, "invalid desktop choice")
	chk(len(c.Kernels) > 0, "select at least one kernel")
	seen := map[string]bool{}
	for _, k := range c.Kernels {
		chk(contains(Kernels, k), "invalid kernel "+k)
		chk(!seen[k], "kernel listed twice: "+k)
		seen[k] = true
		chk(!cachyos.IsKernel(k) || c.CachyOS, "CachyOS kernels need the CachyOS repos (set cachyos to true)")
	}
	if c.Mode == ModeWipe {
		if err := ValidateLayout(c.Layout, uefi); len(c.Layout) > 0 && err != nil {
			errs = append(errs, err)
		}
	}
	if c.Mode == ModeAlongside {
		chk(uefi, "installing alongside another system needs UEFI")
		chk(devRe.MatchString(c.EFIPart), "missing the existing EFI partition")
		if err := ValidateLayout(c.Layout, false); err != nil {
			errs = append(errs, err)
		}
	}
	if c.Mode == ModeManual {
		chk(devRe.MatchString(c.RootPart), "missing root partition")
		if uefi {
			chk(devRe.MatchString(c.EFIPart), "missing EFI partition")
		}
	}
	if c.WifiSSID != "" {
		chk(!strings.ContainsAny(c.WifiSSID+c.WifiPass, "\r\n\x00"), "WiFi SSID or password contains invalid characters")
	}
	return errors.Join(errs...)
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// PartName returns the device node of partition n of disk
// (/dev/sda -> /dev/sda1, /dev/nvme0n1 -> /dev/nvme0n1p1).
func PartName(disk string, n int) string {
	if disk != "" && disk[len(disk)-1] >= '0' && disk[len(disk)-1] <= '9' {
		return fmt.Sprintf("%sp%d", disk, n)
	}
	return fmt.Sprintf("%s%d", disk, n)
}

// ESPMount is where the EFI system partition is mounted. A partition that is
// kept (dual boot) is usually small, so it goes on /efi and the kernels stay
// in /boot on the root file system; a freshly created one is /boot.
func (c Config) ESPMount(uefi bool) string {
	switch {
	case !uefi:
		return ""
	case c.Mode == ModeAlongside, c.Mode == ModeManual && !c.FormatEFI:
		return "/efi"
	}
	return "/boot"
}

// X11Keyboard renders /etc/X11/xorg.conf.d/00-keyboard.conf, the file
// localectl writes; login screens and desktops read the layout from it.
func X11Keyboard(layout, variant string) string {
	s := "Section \"InputClass\"\n" +
		"        Identifier \"system-keyboard\"\n" +
		"        MatchIsKeyboard \"on\"\n" +
		"        Option \"XkbLayout\" \"" + layout + "\"\n"
	if variant != "" {
		s += "        Option \"XkbVariant\" \"" + variant + "\"\n"
	}
	return s + "EndSection\n"
}

// SetGrubVar sets KEY=value in /etc/default/grub text: it replaces an active
// or commented assignment, or appends one. value must already be quoted.
func SetGrubVar(src, key, value string) string {
	re := regexp.MustCompile(`(?m)^#?[ \t]*` + regexp.QuoteMeta(key) + `=.*$`)
	line := key + "=" + value
	if re.MatchString(src) {
		done := false
		return re.ReplaceAllStringFunc(src, func(string) string {
			if done {
				return "" // drop duplicates of the same key
			}
			done = true
			return line
		})
	}
	return strings.TrimRight(src, "\n") + "\n" + line + "\n"
}

// EnableLocale uncomments the given locales in a locale.gen file.
func EnableLocale(in string, locales ...string) string {
	lines := strings.Split(in, "\n")
	for i, l := range lines {
		t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "#"))
		for _, loc := range locales {
			if strings.HasPrefix(t, loc+" ") && strings.HasPrefix(strings.TrimSpace(l), "#") {
				lines[i] = t
			}
		}
	}
	return strings.Join(lines, "\n")
}
