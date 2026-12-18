package install

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"github.com/STR4NG3R/my-setup-arch/internal/extras"
	"github.com/STR4NG3R/my-setup-arch/internal/keymap"
	"github.com/STR4NG3R/my-setup-arch/internal/pkgfile"
	"io/fs"
	"os"
	"regexp"
	"strings"

	"github.com/STR4NG3R/my-setup-arch/internal/cachyos"
	"github.com/STR4NG3R/my-setup-arch/internal/engine"
	"github.com/STR4NG3R/my-setup-arch/internal/setup"
	"github.com/STR4NG3R/my-setup-arch/internal/sysinfo"
)

const target = "/mnt"

const biosBootGUID = "21686148-6449-6E6F-744E-656564454649"

// fsTools maps a file system to the package with its userspace tools
// (mkfs/fsck), which the installed system needs.
var fsTools = map[string]string{"btrfs": "btrfs-progs", "xfs": "xfsprogs", "f2fs": "f2fs-tools"}

// diskCheck is a variable so tests can run the plan without real disks.
var diskCheck = CheckDisk

// CheckDisk refuses to touch a disk that is mounted (outside /mnt), which
// includes the ISO medium.
func CheckDisk(ctx context.Context, path string) error {
	disks, err := ListDisks(ctx)
	if err != nil {
		return err
	}
	d, ok := FindDisk(disks, path)
	if !ok {
		return fmt.Errorf("disk %s does not exist", path)
	}
	if d.Live {
		return fmt.Errorf("disk %s is in use (%s); it will not be touched", path, strings.Join(d.Mounted, ", "))
	}
	// Second, independent check straight from the kernel tables.
	for _, f := range []string{"/proc/mounts", "/proc/swaps"} {
		b, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("could not read %s: %w", f, err)
		}
		for _, m := range MountedOn(string(b), path) {
			if m != target && !strings.HasPrefix(m, target+"/") {
				return fmt.Errorf("disk %s is in use (%s); it will not be touched", path, m)
			}
		}
	}
	return nil
}

// Steps builds the installation plan for c. self is the path of the running
// binary, which is copied to the new system so the post-install phase can run
// after the first boot.
// Picker returns the IDs of the optional components to install. The plan
// calls it once the base system is ready and waits for it, so the user can
// choose while the first steps run. A nil Picker uses Config.Extras.
type Picker func(ctx context.Context) ([]string, error)

func Steps(c Config, info sysinfo.Info, self string, cat extras.Catalog, pick Picker) []engine.Step {
	wipe := c.Mode == ModeWipe
	var parts []Partition // resolved by the "partition" step, used by the next ones
	var keep []OtherOS    // other systems that survive the install (GRUB should list them)
	chroot := func(ctx context.Context, e *engine.Env, args ...string) error {
		return e.Run(ctx, "arch-chroot", append([]string{target}, args...)...)
	}

	return []engine.Step{
		{ID: "ntp", Title: "Sync the clock", Run: func(ctx context.Context, e *engine.Env) error {
			return e.Run(ctx, "timedatectl", "set-ntp", "true")
		}},
		{ID: "partition", Title: partitionTitle(c), Critical: true, Run: func(ctx context.Context, e *engine.Env) error {
			if err := diskCheck(ctx, c.Disk); err != nil {
				return err
			}
			others, err := detectOthers(ctx)
			if err != nil {
				e.Logf("warning: could not look for other systems: %v", err)
			}
			victims := OnDisk(others, c.Disk)
			if c.Mode == ModeWipe && len(victims) > 0 && !c.WipeOthers {
				return fmt.Errorf("%s holds %s: wiping the disk would destroy it (set wipe_other_systems to confirm, or use the alongside mode)", c.Disk, joinOS(victims))
			}
			keep = others
			if c.Mode == ModeWipe {
				keep = OffDisk(others, c.Disk)
			}
			for _, o := range keep {
				e.Logf("found %s: it will be kept and GRUB will list it", o)
			}
			// A previous aborted run may have left /mnt mounted.
			e.Run(ctx, "umount", "-R", target)
			e.Run(ctx, "swapoff", "-a")

			switch c.Mode {
			case ModeManual:
				parts = c.ManualParts(info.UEFI)
				e.Log("manual mode: using the existing partitions")
				return nil
			case ModeAlongside:
				return alongside(ctx, e, c, &parts)
			}
			mib, err := diskMiB(ctx, c.Disk)
			if err != nil {
				return err
			}
			opts := LayoutOpts{Disk: c.Disk, UEFI: info.UEFI, DefaultFS: c.FS, DiskMiB: mib}
			if parts, err = ResolveLayout(c.Layout, opts); err != nil {
				return err
			}
			logPlan(e, parts)
			if err := e.Run(ctx, "wipefs", "-af", c.Disk); err != nil {
				return err
			}
			if err := e.Exec(ctx, engine.Opts{Stdin: SfdiskScript(parts, opts)}, "sfdisk", "--wipe", "always", "--wipe-partitions", "always", c.Disk); err != nil {
				return err
			}
			e.Run(ctx, "partprobe", c.Disk)
			return e.Run(ctx, "udevadm", "settle")
		}},
		{ID: "format", Title: "Format the partitions", Critical: true, Run: func(ctx context.Context, e *engine.Env) error {
			for _, p := range parts {
				if !p.Format || p.FS == "" {
					continue
				}
				if err := e.Run(ctx, mkfsCommand(p)[0], mkfsCommand(p)[1:]...); err != nil {
					return err
				}
			}
			return nil
		}},
		{ID: "mount", Title: "Mount on " + target, Critical: true, Run: func(ctx context.Context, e *engine.Env) error {
			separateHome := false
			for _, p := range parts {
				if p.Mount == "/home" {
					separateHome = true
				}
			}
			const btrfsOpts = "compress=zstd,noatime"
			for _, p := range MountOrder(parts) {
				at := target
				if p.Mount != "/" {
					at = target + p.Mount
				}
				if p.Mount == "/" && p.FS == "btrfs" {
					// @ for the system and, unless /home is its own partition, @home.
					subvols := []string{"@"}
					if !separateHome {
						subvols = append(subvols, "@home")
					}
					if err := e.Run(ctx, "mount", p.Dev, target); err != nil {
						return err
					}
					for _, sv := range subvols {
						if err := e.Run(ctx, "btrfs", "subvolume", "create", target+"/"+sv); err != nil {
							return err
						}
					}
					if err := e.Run(ctx, "umount", target); err != nil {
						return err
					}
					if err := e.Run(ctx, "mount", "-o", btrfsOpts+",subvol=@", p.Dev, target); err != nil {
						return err
					}
					if !separateHome {
						if err := e.Run(ctx, "mkdir", "-p", target+"/home"); err != nil {
							return err
						}
						if err := e.Run(ctx, "mount", "-o", btrfsOpts+",subvol=@home", p.Dev, target+"/home"); err != nil {
							return err
						}
					}
					continue
				}
				if p.Mount != "/" {
					if err := e.Run(ctx, "mkdir", "-p", at); err != nil {
						return err
					}
				}
				args := []string{p.Dev, at}
				if p.FS == "btrfs" {
					args = append([]string{"-o", btrfsOpts}, args...)
				}
				if err := e.Run(ctx, "mount", args...); err != nil {
					return err
				}
			}
			for _, p := range parts {
				if p.FS == "swap" {
					if err := e.Run(ctx, "swapon", p.Dev); err != nil {
						return err
					}
				}
			}
			return nil
		}},
		{ID: "mirrors", Title: "Pick fast mirrors for your region", Desc: "reflector, using the country of " + c.Timezone,
			Skip: func(*engine.Env) string {
				if MirrorCountry(c.Timezone) == "" {
					return "no country for " + c.Timezone
				}
				return ""
			},
			Run: func(ctx context.Context, e *engine.Env) error {
				// Not critical: the mirrorlist of the ISO still works if this fails.
				if err := e.Run(ctx, "reflector", "--country", MirrorCountry(c.Timezone), "--protocol", "https",
					"--latest", "10", "--sort", "rate", "--save", "/etc/pacman.d/mirrorlist"); err != nil {
					e.Log("warning: could not refresh the mirrors, using the ISO defaults")
				}
				return nil
			}},
		{ID: "pacstrap", Title: "Install the base system (pacstrap)", Desc: "packages/pacstrap.packages + kernels: " + strings.Join(c.Kernels, ", "),
			Critical: true, Run: func(ctx context.Context, e *engine.Env) error {
				pk, err := pkgfile.Load(e.Assets, "pacstrap")
				if err != nil {
					return err
				}
				// CachyOS kernels are installed later, once the repo exists.
				// pacstrap gets the stock kernels, and always at least "linux",
				// which then stays as a fallback.
				stock := 0
				for _, k := range c.Kernels {
					if !cachyos.IsKernel(k) {
						pk = append(pk, k)
						stock++
					}
				}
				if stock == 0 {
					pk = append(pk, "linux")
				}
				if info.CPUVendor != "" {
					pk = append(pk, info.CPUVendor+"-ucode")
				}
				if info.UEFI {
					pk = append(pk, "efibootmgr")
				}
				for _, fs := range FSSet(parts) {
					if p, ok := fsTools[fs]; ok {
						pk = append(pk, p)
					}
				}
				if len(keep) > 0 || !wipe {
					pk = append(pk, "os-prober")
				}
				if HasKind(keep, KindWindows) {
					pk = append(pk, "ntfs-3g")
				}
				if b, err := os.ReadFile("/etc/pacman.conf"); err == nil {
					if t := engine.TunePacmanConf(string(b)); t != string(b) {
						if err := e.WriteFile(ctx, "/etc/pacman.conf", t, 0o644); err != nil {
							return err
						}
					}
				}
				return e.Run(ctx, "pacstrap", append([]string{"-K", target}, pk...)...)
			}},
		{ID: "fstab", Title: "Generate fstab", Critical: true, Run: func(ctx context.Context, e *engine.Env) error {
			return e.Run(ctx, "sh", "-c", "genfstab -U "+target+" > "+target+"/etc/fstab")
		}},
		{ID: "system", Title: "Configure time zone, language and keyboard", Desc: c.Timezone + " · " + c.Locale + " · " + c.Keymap,
			Critical: true, Run: func(ctx context.Context, e *engine.Env) error {
				if err := chroot(ctx, e, "ln", "-sf", "/usr/share/zoneinfo/"+c.Timezone, "/etc/localtime"); err != nil {
					return err
				}
				if err := chroot(ctx, e, "hwclock", "--systohc"); err != nil {
					return err
				}
				if gen, err := os.ReadFile(target + "/etc/locale.gen"); err == nil {
					out := EnableLocale(string(gen), c.Locale, "en_US.UTF-8")
					if err := e.WriteFile(ctx, target+"/etc/locale.gen", out, 0o644); err != nil {
						return err
					}
				} else if !e.DryRun {
					return err
				}
				if err := chroot(ctx, e, "locale-gen"); err != nil {
					return err
				}
				files := []struct{ path, body string }{
					{"/etc/locale.conf", "LANG=" + c.Locale + "\n"},
					{"/etc/vconsole.conf", "KEYMAP=" + c.Keymap + "\n"},
					{"/etc/X11/xorg.conf.d/00-keyboard.conf", X11Keyboard(c.XKBLayout, c.XKBVariant)},
					{"/etc/hostname", c.Hostname + "\n"},
					{"/etc/hosts", fmt.Sprintf("127.0.0.1\tlocalhost\n::1\t\tlocalhost\n127.0.1.1\t%s.localdomain\t%s\n", c.Hostname, c.Hostname)},
				}
				for _, f := range files {
					if err := e.WriteFile(ctx, target+f.path, f.body, 0o644); err != nil {
						return err
					}
				}
				if gen, err := os.ReadFile(target + "/etc/pacman.conf"); err == nil {
					if t := engine.TunePacmanConf(string(gen)); t != string(gen) {
						if err := e.WriteFile(ctx, target+"/etc/pacman.conf", t, 0o644); err != nil {
							return err
						}
					}
				}
				if c.WifiSSID != "" {
					return e.WriteFile(ctx, target+"/etc/NetworkManager/system-connections/"+SafeName(c.WifiSSID)+".nmconnection", NMConnection(c.WifiSSID, c.WifiPass), 0o600)
				}
				return nil
			}},
		{ID: "cachyos", Title: "Add CachyOS repos and optimize the base packages", Desc: "x86-64-v3/v4 builds; a full upgrade replaces the base packages",
			Critical: true,
			Skip: func(*engine.Env) string {
				if !c.CachyOS {
					return "standard Arch packages selected"
				}
				return ""
			},
			Run: func(ctx context.Context, e *engine.Env) error { return cachyos.InstallRepo(ctx, e, target) }},
		{ID: "kernel", Title: "Install the CachyOS kernels", Desc: strings.Join(cachyosKernels(c.Kernels), ", ") + " (the stock kernel stays as a fallback)",
			Critical: true,
			Skip: func(*engine.Env) string {
				if len(cachyosKernels(c.Kernels)) == 0 {
					return "no CachyOS kernel selected"
				}
				return ""
			},
			Run: func(ctx context.Context, e *engine.Env) error {
				for _, k := range cachyosKernels(c.Kernels) {
					if err := cachyos.InstallKernel(ctx, e, target, k, false); err != nil {
						return err
					}
				}
				return nil
			}},
		{ID: "bootloader", Title: "Install GRUB", Desc: bootDesc(info.UEFI) + bootOrderDesc(c.Kernels), Critical: true, Run: func(ctx context.Context, e *engine.Env) error {
			var err error
			if info.UEFI {
				err = chroot(ctx, e, "grub-install", "--target=x86_64-efi", "--efi-directory="+c.ESPMount(true), "--bootloader-id=GRUB")
			} else {
				err = chroot(ctx, e, "grub-install", "--target=i386-pc", c.Disk)
			}
			if err != nil {
				return err
			}
			defaults := target + "/etc/default/grub"
			b, _ := os.ReadFile(defaults) // missing in dry-run
			cfg := string(b)
			if len(keep) > 0 || !wipe {
				cfg = SetGrubVar(cfg, "GRUB_DISABLE_OS_PROBER", "false")
			}
			if len(c.Kernels) > 1 {
				// Flat menu with the first kernel on top (and therefore the
				// default entry). GRUB lists the remaining ones in its own order.
				cfg = SetGrubVar(cfg, "GRUB_DISABLE_SUBMENU", "y")
				cfg = SetGrubVar(cfg, "GRUB_TOP_LEVEL", `"/boot/vmlinuz-`+c.Kernels[0]+`"`)
			}
			if cfg != string(b) {
				if err := e.WriteFile(ctx, defaults, cfg, 0o644); err != nil {
					return err
				}
			}
			return chroot(ctx, e, "grub-mkconfig", "-o", "/boot/grub/grub.cfg")
		}},
		{ID: "users", Title: "Create user " + c.User, Desc: "wheel group with sudo; root " + rootDesc(c), Critical: true, Run: func(ctx context.Context, e *engine.Env) error {
			if err := chroot(ctx, e, "useradd", "-m", "-G", "wheel,video,input", "-s", "/bin/bash", c.User); err != nil {
				return err
			}
			if err := e.Exec(ctx, engine.Opts{Stdin: c.User + ":" + c.Password + "\n"}, "arch-chroot", target, "chpasswd"); err != nil {
				return err
			}
			if c.RootPassword != "" {
				if err := e.Exec(ctx, engine.Opts{Stdin: "root:" + c.RootPassword + "\n"}, "arch-chroot", target, "chpasswd"); err != nil {
					return err
				}
			} else if err := chroot(ctx, e, "passwd", "-l", "root"); err != nil {
				return err
			}
			if err := e.WriteFile(ctx, target+"/etc/sudoers.d/10-wheel", "%wheel ALL=(ALL:ALL) ALL\n", 0o440); err != nil {
				return err
			}
			return chroot(ctx, e, "visudo", "-c", "-f", "/etc/sudoers.d/10-wheel")
		}},
		{ID: "services", Title: "Enable services (network, time sync, weekly TRIM)", Critical: true, Run: func(ctx context.Context, e *engine.Env) error {
			if err := e.WriteFile(ctx, target+"/etc/systemd/system/fstrim.timer.d/override.conf", setup.FstrimDropIn, 0o644); err != nil {
				return err
			}
			return chroot(ctx, e, "systemctl", "enable", "NetworkManager.service", "systemd-timesyncd.service", "fstrim.timer")
		}},
		{ID: "extras", Title: "Optional components", Desc: "Desktops, AI and multimedia picked while the base system installed",
			Expand: func(ctx context.Context, e *engine.Env) ([]engine.Step, error) {
				ids := c.Extras
				if pick != nil {
					e.Log("base system ready: waiting for your choice of optional components")
					var err error
					if ids, err = pick(ctx); err != nil {
						return nil, err
					}
				}
				opts, err := cat.Resolve(ids)
				if err != nil {
					return nil, err
				}
				if len(opts) == 0 {
					e.Log("no optional components selected: run arch-setup later to add them")
					return nil, nil
				}
				names := make([]string, len(opts))
				for i, o := range opts {
					names[i] = o.Title
				}
				e.Logf("selected: %s", strings.Join(names, ", "))
				return extrasTarget(c, info).Steps(opts, hardwareStep(c, info)), nil
			}},
		{ID: "handoff", Title: "Copy arch-setup to the new system", Desc: "After rebooting, run arch-setup for the desktop and dotfiles", Run: func(ctx context.Context, e *engine.Env) error {
			return e.Run(ctx, "install", "-Dm755", self, target+"/usr/local/bin/arch-setup")
		}},
		{ID: "unmount", Title: "Unmount", Run: func(ctx context.Context, e *engine.Env) error {
			return e.Run(ctx, "umount", "-R", target)
		}},
	}
}

func cachyosKernels(ks []string) []string {
	var out []string
	for _, k := range ks {
		if cachyos.IsKernel(k) {
			out = append(out, k)
		}
	}
	return out
}

func bootOrderDesc(ks []string) string {
	if len(ks) < 2 {
		return ""
	}
	return "; boots " + ks[0] + " by default"
}

// detectOthers, freeRegion and existingNums are variables so tests can stub
// the parts that read real disks.
var (
	detectOthers = func(ctx context.Context) ([]OtherOS, error) {
		_, o, err := DetectAll(ctx)
		return o, err
	}
	freeRegion   = LargestFree
	existingNums = func(ctx context.Context, disk string) ([]int, error) {
		disks, err := ListDisks(ctx)
		if err != nil {
			return nil, err
		}
		d, ok := FindDisk(disks, disk)
		if !ok {
			return nil, fmt.Errorf("disk %s does not exist", disk)
		}
		var n []int
		for _, p := range d.Parts {
			n = append(n, p.Num)
		}
		return n, nil
	}
)

func joinOS(l []OtherOS) string {
	s := make([]string, len(l))
	for i, o := range l {
		s[i] = o.String()
	}
	return strings.Join(s, ", ")
}

func logPlan(e *engine.Env, parts []Partition) {
	for _, p := range parts {
		e.Logf("plan: %-16s %-6s %-6s %7d MiB%s", p.Dev, orDash(p.Mount), orDash(p.FS), p.SizeMiB, map[bool]string{true: " (rest)", false: ""}[p.Rest])
	}
}

// alongside creates the new partitions in the largest free region of the disk
// and leaves everything that exists untouched. The kept EFI partition goes first
// in parts (not formatted).
func alongside(ctx context.Context, e *engine.Env, c Config, parts *[]Partition) error {
	region, err := freeRegion(ctx, c.Disk)
	if err != nil {
		return err
	}
	used, err := existingNums(ctx, c.Disk)
	if err != nil {
		return err
	}
	opts := LayoutOpts{Disk: c.Disk, UEFI: true, DefaultFS: c.FS, DiskMiB: region.SizeMiB, Append: true,
		StartMiB: region.StartMiB, Nums: FreeNumbers(used, len(c.Layout))}
	created, err := ResolveLayout(c.Layout, opts)
	if err != nil {
		return err
	}
	e.Logf("free space: %d MiB at %d MiB; existing partitions are not touched", region.SizeMiB, region.StartMiB)
	logPlan(e, created)
	if err := e.Exec(ctx, engine.Opts{Stdin: SfdiskScript(created, opts)}, "sfdisk", "--append", "--wipe-partitions", "always", c.Disk); err != nil {
		return err
	}
	e.Run(ctx, "partprobe", c.Disk)
	if err := e.Run(ctx, "udevadm", "settle"); err != nil {
		return err
	}
	if !e.DryRun {
		for _, p := range created {
			if _, err := os.Stat(p.Dev); err != nil {
				return fmt.Errorf("the new partition %s did not appear", p.Dev)
			}
		}
	}
	esp := Partition{Dev: c.EFIPart, Mount: c.ESPMount(true), FS: "vfat", Type: "U"}
	*parts = append([]Partition{esp}, created...)
	return nil
}

// diskMiB returns the size of a disk in MiB (a variable so tests can stub it).
var diskMiB = func(ctx context.Context, disk string) (int, error) {
	disks, err := ListDisks(ctx)
	if err != nil {
		return 0, err
	}
	d, ok := FindDisk(disks, disk)
	if !ok || d.Bytes == 0 {
		return 0, fmt.Errorf("could not read the size of %s", disk)
	}
	return d.MiB(), nil
}

func mkfsCommand(p Partition) []string {
	switch p.FS {
	case "vfat":
		return []string{"mkfs.fat", "-F32", p.Dev}
	case "swap":
		return []string{"mkswap", p.Dev}
	case "btrfs":
		return []string{"mkfs.btrfs", "-f", p.Dev}
	case "xfs":
		return []string{"mkfs.xfs", "-f", p.Dev}
	case "f2fs":
		return []string{"mkfs.f2fs", "-f", p.Dev}
	}
	return []string{"mkfs.ext4", "-F", p.Dev}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func partitionTitle(c Config) string {
	switch c.Mode {
	case ModeWipe:
		return "Partition " + c.Disk + " (ERASES THE WHOLE DISK)"
	case ModeAlongside:
		return "Add partitions in the free space of " + c.Disk + " (nothing is erased)"
	}
	return "Use existing partitions on " + c.Disk
}

func bootDesc(uefi bool) string {
	if uefi {
		return "UEFI (grub-install x86_64-efi)"
	}
	return "BIOS (grub-install i386-pc)"
}

func rootDesc(c Config) string {
	if c.RootPassword == "" {
		return "locked"
	}
	return "with a password"
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// SafeName turns an SSID into a file-name-safe token.
func SafeName(s string) string { return unsafeName.ReplaceAllString(s, "_") }

// NMConnection renders a NetworkManager keyfile for a WiFi network.
func NMConnection(ssid, pass string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[connection]\nid=%s\nuuid=%s\ntype=wifi\nautoconnect=true\n\n[wifi]\nmode=infrastructure\nssid=%s\n\n", ssid, uuid(), ssid)
	if pass != "" {
		fmt.Fprintf(&b, "[wifi-security]\nkey-mgmt=wpa-psk\npsk=%s\n\n", pass)
	}
	b.WriteString("[ipv4]\nmethod=auto\n\n[ipv6]\nmethod=auto\n")
	return b.String()
}

func uuid() string {
	var u [16]byte
	if _, err := rand.Read(u[:]); err != nil {
		panic(errors.New("no entropy available"))
	}
	u[6] = (u[6] & 0x0f) | 0x40
	u[8] = (u[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:])
}

// extrasTarget installs the optional components inside the new system.
func extrasTarget(c Config, info sysinfo.Info) extras.Target {
	return extras.Target{
		Root: target,
		Hooks: map[string]extras.Hook{
			"hyprland": func(ctx context.Context, e *engine.Env, _ extras.Option) error { return configureHyprland(ctx, e, c) },
			"sshtui":   setup.SSHTUIHook(target),
			"ollama": func(ctx context.Context, e *engine.Env, _ extras.Option) error {
				lists, backend := setup.AILists(info)
				names, err := pkgfile.Load(e.Assets, lists...)
				if err != nil {
					return err
				}
				e.Logf("Ollama backend: %s", backend)
				return e.Run(ctx, "arch-chroot", append([]string{target, "pacman", "-Syu", "--needed", "--noconfirm"}, names...)...)
			},
		},
		BeforeDM: func(ctx context.Context, e *engine.Env, dm string) error {
			if dm != "greetd.service" {
				return nil
			}
			names, err := pkgfile.Load(e.Assets, "greetd")
			if err != nil {
				return err
			}
			if err := e.Run(ctx, "arch-chroot", append([]string{target, "pacman", "-Syu", "--needed", "--noconfirm"}, names...)...); err != nil {
				return err
			}
			tpl, err := fs.ReadFile(e.Assets, "installation_folder/greetd/config.toml")
			if err != nil {
				return err
			}
			return e.WriteFile(ctx, target+"/etc/greetd/config.toml", strings.ReplaceAll(string(tpl), "@HOME@", "/home/"+c.User), 0o644)
		},
	}
}

// hardwareStep installs what any desktop needs from the hardware: the GPU
// drivers (with kernel headers for DKMS) and Bluetooth.
func hardwareStep(c Config, info sysinfo.Info) engine.Step {
	return engine.Step{ID: "hardware", Title: "Install GPU drivers" + map[bool]string{true: " and Bluetooth", false: ""}[info.Bluetooth],
		Run: func(ctx context.Context, e *engine.Env) error {
			names, err := hardwarePackages(e, c, info)
			if err != nil {
				return err
			}
			if err := e.Run(ctx, "arch-chroot", append([]string{target, "pacman", "-Syu", "--needed", "--noconfirm"}, names...)...); err != nil {
				return err
			}
			if _, _, nvidia := setup.GPULists(info); nvidia {
				if err := e.WriteFile(ctx, target+"/etc/modprobe.d/nvidia.conf", setup.NvidiaModprobe, 0o644); err != nil {
					return err
				}
			}
			if info.Bluetooth {
				return e.Run(ctx, "arch-chroot", target, "systemctl", "enable", "bluetooth.service")
			}
			return nil
		}}
}

// hardwarePackages lists the GPU driver packages, Bluetooth and, for DKMS
// drivers, the headers of every installed kernel.
func hardwarePackages(e *engine.Env, c Config, info sysinfo.Info) ([]string, error) {
	lists, _, nvidia := setup.GPULists(info)
	if info.Bluetooth {
		lists = append(lists, "bluetooth")
	}
	names, err := pkgfile.Load(e.Assets, lists...)
	if err != nil {
		return nil, err
	}
	if nvidia {
		kernels := append([]string(nil), c.Kernels...)
		stock := false
		for _, k := range kernels {
			stock = stock || !cachyos.IsKernel(k)
		}
		if !stock {
			kernels = append(kernels, "linux") // pacstrap installs it as the fallback
		}
		for _, k := range kernels {
			names = append(names, k+"-headers")
		}
	}
	return names, nil
}

// hyprSession lets any login manager start Hyprland with this repo's Lua
// config (the stock session would not pass --config).
const hyprSession = `[Desktop Entry]
Name=Hyprland (dotfiles)
Comment=Hyprland with the configuration in ~/.config/hypr/hyprland.lua
Exec=sh -c 'exec Hyprland --config "$HOME/.config/hypr/hyprland.lua"'
Type=Application
`

// configureHyprland copies the Hyprland dotfiles to the new user, applies the
// chosen keyboard layout and adds a session entry for login managers.
func configureHyprland(ctx context.Context, e *engine.Env, c Config) error {
	home := target + "/home/" + c.User
	if err := e.CopyTree("installation_folder/hyper", home+"/.config"); err != nil {
		return err
	}
	layout, variant := c.XKBLayout, c.XKBVariant
	if layout == "" {
		layout, variant = keymap.XKB(c.Keymap)
	}
	src, err := fs.ReadFile(e.Assets, "installation_folder/hyper/hypr/settings.lua")
	if err != nil {
		return err
	}
	if !e.DryRun {
		patched := setup.PatchKbLayout(string(src), layout, variant)
		if err := os.WriteFile(home+"/.config/hypr/settings.lua", []byte(patched), 0o644); err != nil {
			return err
		}
	}
	e.Logf("Hyprland keyboard: kb_layout=%s kb_variant=%s", layout, variant)
	if err := e.Run(ctx, "arch-chroot", target, "chown", "-R", c.User+":"+c.User, "/home/"+c.User+"/.config"); err != nil {
		return err
	}
	return e.WriteFile(ctx, target+"/usr/share/wayland-sessions/hyprland-dotfiles.desktop", hyprSession, 0o644)
}
