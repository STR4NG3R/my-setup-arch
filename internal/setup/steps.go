// Package setup defines the post-installation steps (run on an installed
// Arch system as a normal user with sudo).
package setup

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/STR4NG3R/my-setup-arch/internal/cachyos"
	"github.com/STR4NG3R/my-setup-arch/internal/engine"
	"github.com/STR4NG3R/my-setup-arch/internal/extras"
	"github.com/STR4NG3R/my-setup-arch/internal/keymap"
	"github.com/STR4NG3R/my-setup-arch/internal/sysinfo"
)

// FstrimDropIn makes the periodic TRIM schedule explicit: weekly, catching up
// after downtime, with a random delay so it does not coincide with other jobs.
const FstrimDropIn = "[Timer]\nOnCalendar=\nOnCalendar=weekly\nPersistent=true\nRandomizedDelaySec=1h\n"

// EnableFstrim installs the drop-in and enables fstrim.timer. Filesystems or
// devices without TRIM support are ignored by fstrim itself.
func EnableFstrim(ctx context.Context, e *engine.Env) error {
	if err := e.WriteFile(ctx, "/etc/systemd/system/fstrim.timer.d/override.conf", FstrimDropIn, 0o644); err != nil {
		return err
	}
	if err := e.Sudo(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	return e.Sudo(ctx, "systemctl", "enable", "--now", "fstrim.timer")
}

// Steps returns the ordered list of post-install steps.
func Steps(info sysinfo.Info, cat extras.Catalog) []engine.Step {
	return append(baseSteps(info), ExtraSteps(info, cat)...)
}

// HostTarget installs optional components on the running system.
func HostTarget(info sysinfo.Info) extras.Target {
	return extras.Target{
		// The Hyprland dotfiles have their own step here, and "no login
		// manager" is an install-time choice.
		SkipHooks: map[string]bool{"hyprland": true, "nologin": true},
		Hooks: map[string]extras.Hook{
			"sshtui": SSHTUIHook(""),
			"ollama": func(ctx context.Context, e *engine.Env, _ extras.Option) error {
				lists, backend := AILists(info)
				e.Logf("Ollama backend: %s", backend)
				if err := e.InstallPackages(ctx, lists...); err != nil {
					return err
				}
				e.Log("Ollama listens on 127.0.0.1:11434. Download a model with: ollama pull <model> (see https://ollama.com/library)")
				return nil
			},
		},
	}
}

// ExtraSteps offers every optional component of the catalog as an unchecked
// step; desktops also enable their login manager when none is set up yet.
func ExtraSteps(info sysinfo.Info, cat extras.Catalog) []engine.Step {
	t := HostTarget(info)
	var out []engine.Step
	for _, g := range cat.Groups {
		for _, o := range g.Options {
			if !t.Usable(o) {
				continue
			}
			st := t.OptionStep(o)
			st.Title = g.Title + ": " + o.Title
			if o.ID == "ai/ollama" {
				st.Desc = aiDesc(info)
			}
			if o.DM != "" {
				opt, run := o, st.Run
				st.Run = func(ctx context.Context, e *engine.Env) error {
					if err := run(ctx, e); err != nil {
						return err
					}
					return t.EnableDM(ctx, e, opt.DM)
				}
			}
			out = append(out, st)
		}
	}
	return out
}

func baseSteps(info sysinfo.Info) []engine.Step {
	return []engine.Step{
		{ID: "repos", Title: "Configure pacman", Desc: "Color, ParallelDownloads and the multilib repo (needed for lib32-*)",
			Default: true, Critical: true, Run: tunePacman},
		{ID: "cachyos", Title: "Extra repos: CachyOS (optimized packages)",
			Desc:    "x86-64-v3/v4 builds. Runs before the upgrade, so the whole system is switched to optimized packages. Runs the official script as root; no signature check.",
			Default: info.V3,
			Skip: func(*engine.Env) string {
				if !info.V3 {
					return "CPU does not support x86-64-v3"
				}
				return ""
			}, Run: func(ctx context.Context, e *engine.Env) error { return cachyos.InstallRepo(ctx, e, "") }},
		{ID: "upgrade", Title: "Upgrade the system", Desc: "pacman -Syu",
			Default: true, Critical: true, Run: func(ctx context.Context, e *engine.Env) error {
				if err := e.Sudo(ctx, "pacman", "-Syu", "--noconfirm"); err != nil {
					return err
				}
				e.ResetRepoCache()
				return nil
			}},
		{ID: "base", Title: "Base packages", Desc: "git, base-devel, NetworkManager, PipeWire… (packages/base.packages)",
			Default: true, Critical: true, Run: func(ctx context.Context, e *engine.Env) error {
				if err := e.InstallPackages(ctx, "base"); err != nil {
					return err
				}
				return e.Sudo(ctx, "systemctl", "enable", "--now", "NetworkManager.service")
			}},
		{ID: "cachyos-kernel", Title: "CachyOS kernel (suggested)",
			Desc:    "linux-cachyos + headers (BORE scheduler, tuned for desktop). Your current kernel stays as a fallback. Needs the CachyOS repos.",
			Default: info.V3, Run: func(ctx context.Context, e *engine.Env) error {
				return cachyos.InstallKernel(ctx, e, "", cachyos.KernelDefault, true)
			}},
		{ID: "cachyos-lts", Title: "CachyOS LTS kernel", Desc: "linux-cachyos-lts + headers: a second, steadier kernel to boot if an update goes wrong. Needs the CachyOS repos.",
			Run: func(ctx context.Context, e *engine.Env) error {
				return cachyos.InstallKernel(ctx, e, "", cachyos.KernelLTS, true)
			}},
		{ID: "ucode", Title: "CPU microcode", Desc: "intel-ucode or amd-ucode depending on the CPU",
			Default: true,
			Skip: func(*engine.Env) string {
				if info.CPUVendor == "" {
					return "unknown CPU"
				}
				return ""
			},
			Run: func(ctx context.Context, e *engine.Env) error { return e.InstallPackages(ctx, "ucode-"+info.CPUVendor) }},
		{ID: "gpu", Title: "GPU drivers", Desc: gpuDesc(info), Default: true, Run: gpuDrivers(info)},
		{ID: "bluetooth", Title: "Bluetooth", Desc: "bluez + service",
			Default: true,
			Skip: func(*engine.Env) string {
				if !info.Bluetooth {
					return "no Bluetooth hardware detected"
				}
				return ""
			},
			Run: func(ctx context.Context, e *engine.Env) error {
				if err := e.InstallPackages(ctx, "bluetooth"); err != nil {
					return err
				}
				return e.Sudo(ctx, "systemctl", "enable", "--now", "bluetooth.service")
			}},
		{ID: "paru", Title: "paru (AUR helper, optional)", Desc: "Nothing in packages/ needs the AUR. Install it only if you want it for your own packages; AUR packages are built without reviewing the PKGBUILD",
			Run: installParu},
		{ID: "cli", Title: "CLI tools and fonts", Desc: "fish, neovim, ripgrep, lazygit… (packages/cli.packages)",
			Default: true, Run: func(ctx context.Context, e *engine.Env) error { return e.InstallPackages(ctx, "cli") }},
		{ID: "shell", Title: "fish as the default shell", Default: true, Run: setShell},
		{ID: "fstrim", Title: "Periodic SSD TRIM (fstrim.timer)", Desc: "Runs fstrim every week; if the machine was off, at the next boot",
			Default: true, Run: EnableFstrim},
		{ID: "maintenance", Title: "Maintenance services", Desc: "Package cache cleanup, mirror refresh and time sync",
			Default: true, Run: func(ctx context.Context, e *engine.Env) error {
				return e.Sudo(ctx, "systemctl", "enable", "--now", "paccache.timer", "reflector.timer", "systemd-timesyncd.service")
			}},
		{ID: "gui", Title: "Graphical utilities", Desc: "Thunar, gvfs, GTK theme (packages/gui.packages)",
			Default: true, Run: func(ctx context.Context, e *engine.Env) error { return e.InstallPackages(ctx, "gui") }},
		{ID: "hyprland", Title: "Hyprland + configuration", Desc: "Packages from packages/hyper.packages, configs in ~/.config and the video/input groups",
			Default: true, Run: hyprland},
		{ID: "apps", Title: "Apps used by the shortcuts", Desc: "firefox, code, dbeaver (packages/apps.packages)",
			Run: func(ctx context.Context, e *engine.Env) error { return e.InstallPackages(ctx, "apps") }},
		{ID: "greetd", Title: "greetd + tuigreet", Desc: "Login manager that starts Hyprland; replaces the current display manager",
			Run: greetd},
		{ID: "zram", Title: "zram (compressed swap in RAM)", Desc: "zram-generator, RAM/2 with zstd, swappiness=90",
			Default: true, Run: zram},
		{ID: "swapfile", Title: "Secondary 8G swapfile", Desc: "Skipped when free space is low; uses btrfs mkswapfile on btrfs",
			Run: swapfile},
		{ID: "dotfiles", Title: "Copy configs to ~/.config", Desc: "Anything overwritten is backed up in ~/.config-backup/",
			Default: true, Run: dotfiles},
		{ID: "astronvim", Title: "AstroNvim", Desc: "Official template + plugin sync",
			Default: true, Run: astronvim},
	}
}

func tunePacman(ctx context.Context, e *engine.Env) error {
	b, err := os.ReadFile("/etc/pacman.conf")
	if err != nil {
		return err
	}
	out := engine.TunePacmanConf(string(b))
	if out == string(b) {
		e.Log("pacman.conf was already configured")
		return nil
	}
	return e.WriteFile(ctx, "/etc/pacman.conf", out, 0o644)
}

func gpuDesc(info sysinfo.Info) string {
	if len(info.GPUs) == 0 {
		return "No GPU detected: generic mesa"
	}
	return "Detected: " + strings.Join(info.GPUs, " + ")
}

// GPULists returns the package lists for the detected GPUs, and whether the
// machine is hybrid (NVIDIA + integrated) or has an NVIDIA GPU.
func GPULists(info sysinfo.Info) (lists []string, hybrid, nvidia bool) {
	has := map[string]bool{}
	for _, g := range info.GPUs {
		has[g] = true
		lists = append(lists, "gpu-"+g)
	}
	if len(lists) == 0 {
		lists = append(lists, "gpu-generic")
	}
	hybrid = has["nvidia"] && (has["intel"] || has["amd"])
	if hybrid {
		lists = append(lists, "gpu-nvidia-hybrid")
	}
	return lists, hybrid, has["nvidia"]
}

// AILists returns the package lists for local AI and a short name of the
// backend: CUDA on NVIDIA (also on hybrid laptops), Vulkan on AMD and Intel,
// CPU only otherwise.
func AILists(info sysinfo.Info) ([]string, string) {
	has := map[string]bool{}
	for _, g := range info.GPUs {
		has[g] = true
	}
	switch {
	case has["nvidia"]:
		return []string{"ai", "ai-nvidia"}, "CUDA"
	case has["amd"]:
		return []string{"ai", "ai-amd"}, "Vulkan"
	case has["intel"]:
		return []string{"ai", "ai-intel"}, "Vulkan"
	}
	return []string{"ai"}, "CPU"
}

func aiDesc(info sysinfo.Info) string {
	_, backend := AILists(info)
	size := map[string]string{"CUDA": "about 700 MiB plus the cuda package (several GB)", "Vulkan": "about 100 MiB", "CPU": "about 80 MiB"}[backend]
	return "Runs language models locally with Ollama, " + backend + " backend for your GPU (" + size + "). Models are downloaded separately with \"ollama pull\"."
}

// NvidiaModprobe enables modesetting, which Wayland compositors need.
const NvidiaModprobe = "options nvidia_drm modeset=1 fbdev=1\n"

func gpuDrivers(info sysinfo.Info) func(context.Context, *engine.Env) error {
	return func(ctx context.Context, e *engine.Env) error {
		lists, hybrid, nvidia := GPULists(info)
		if err := e.InstallPackages(ctx, lists...); err != nil {
			return err
		}
		if nvidia {
			// DKMS needs the headers of every installed kernel, not only "linux".
			if err := installKernelHeaders(ctx, e); err != nil {
				return err
			}
		}
		if hybrid {
			if err := e.Sudo(ctx, "systemctl", "enable", "--now", "switcheroo-control.service"); err != nil {
				return err
			}
		}
		if nvidia {
			return e.WriteFile(ctx, "/etc/modprobe.d/nvidia.conf", NvidiaModprobe, 0o644)
		}
		return nil
	}
}

var kernelRe = regexp.MustCompile(`^linux(-(lts|zen|hardened|cachyos(-[a-z0-9]+)*))?$`)

// installKernelHeaders installs the -headers package of each installed kernel.
func installKernelHeaders(ctx context.Context, e *engine.Env) error {
	out, err := e.Query(ctx, "pacman", "-Qq")
	if err != nil {
		return nil // dry-run on a non-Arch host, or pacman unavailable
	}
	var hdrs []string
	for _, n := range strings.Fields(out) {
		if kernelRe.MatchString(n) {
			hdrs = append(hdrs, n+"-headers")
		}
	}
	if len(hdrs) == 0 {
		return nil
	}
	return e.InstallNames(ctx, hdrs)
}

func installParu(ctx context.Context, e *engine.Env) error {
	if _, err := exec.LookPath("paru"); err == nil && !e.DryRun {
		e.Log("paru is already installed")
		return nil
	}
	if err := e.Sudo(ctx, "pacman", "-S", "--needed", "--noconfirm", "git", "base-devel"); err != nil {
		return err
	}
	if e.DryRun {
		e.Log("[dry-run] git clone paru-bin && makepkg -si")
		return nil
	}
	tmp, err := os.MkdirTemp("", "paru-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := e.Run(ctx, "git", "clone", "https://aur.archlinux.org/paru-bin.git", tmp+"/paru-bin"); err != nil {
		return err
	}
	return e.Exec(ctx, engine.Opts{Dir: tmp + "/paru-bin"}, "makepkg", "-si", "--noconfirm")
}

func setShell(ctx context.Context, e *engine.Env) error {
	out, _ := e.Query(ctx, "getent", "passwd", e.User)
	f := strings.Split(strings.TrimSpace(out), ":")
	if len(f) >= 7 && f[6] == "/usr/bin/fish" {
		e.Log("fish is already the default shell")
		return nil
	}
	return e.Sudo(ctx, "chsh", "-s", "/usr/bin/fish", e.User)
}

func hyprland(ctx context.Context, e *engine.Env) error {
	if err := e.InstallPackages(ctx, "hyper"); err != nil {
		return err
	}
	if err := e.CopyTree("installation_folder/hyper", filepath.Join(e.Home, ".config")); err != nil {
		return err
	}
	if err := applyKeyboard(e); err != nil {
		return err
	}
	return e.Sudo(ctx, "usermod", "-aG", "video,input", e.User)
}

// x11KeyboardRe reads the options of /etc/X11/xorg.conf.d/00-keyboard.conf.
var x11KeyboardRe = regexp.MustCompile(`(?m)^\s*Option\s+"Xkb(Layout|Variant)"\s+"([^"]*)"`)

// ParseX11Keyboard returns the first layout and variant of a 00-keyboard.conf.
func ParseX11Keyboard(conf string) (layout, variant string) {
	first := func(s string) string { f, _, _ := strings.Cut(s, ","); return f }
	for _, m := range x11KeyboardRe.FindAllStringSubmatch(conf, -1) {
		if m[1] == "Layout" {
			layout = first(m[2])
		} else {
			variant = first(m[2])
		}
	}
	return layout, variant
}

// systemKeyboard returns the XKB layout of the installed system: the X11
// config written by arch-setup install (or localectl) first, then the console
// keymap.
func systemKeyboard() (layout, variant, from string) {
	if b, err := os.ReadFile("/etc/X11/xorg.conf.d/00-keyboard.conf"); err == nil {
		if l, v := ParseX11Keyboard(string(b)); l != "" {
			return l, v, "00-keyboard.conf"
		}
	}
	if vc, err := os.ReadFile("/etc/vconsole.conf"); err == nil {
		for _, l := range strings.Split(string(vc), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(l), "KEYMAP="); ok {
				km := strings.Trim(v, `"'`)
				la, va := keymap.XKB(km)
				return la, va, "KEYMAP=" + km
			}
		}
	}
	return "", "", ""
}

// applyKeyboard sets kb_layout/kb_variant in Hyprland's settings.lua from the
// system keyboard.
func applyKeyboard(e *engine.Env) error {
	layout, variant, from := systemKeyboard()
	if layout == "" {
		return nil // not installed with arch-setup: keep the repo default
	}
	path := filepath.Join(e.Home, ".config", "hypr", "settings.lua")
	b, err := os.ReadFile(path)
	if err != nil {
		if e.DryRun {
			return nil
		}
		return err
	}
	out := PatchKbLayout(string(b), layout, variant)
	e.Logf("Hyprland keyboard: kb_layout=%s kb_variant=%s (from %s)", layout, variant, from)
	if e.DryRun || out == string(b) {
		return nil
	}
	return os.WriteFile(path, []byte(out), 0o644)
}

var (
	kbLayoutRe  = regexp.MustCompile(`(?m)^([ \t]*)kb_layout[ \t]*=[ \t]*"[^"]*",?`)
	kbVariantRe = regexp.MustCompile(`(?m)^[ \t]*kb_variant[ \t]*=[ \t]*"[^"]*",?\n`)
)

// PatchKbLayout rewrites kb_layout (and kb_variant) in a Hyprland Lua config.
func PatchKbLayout(src, layout, variant string) string {
	src = kbVariantRe.ReplaceAllString(src, "")
	return kbLayoutRe.ReplaceAllStringFunc(src, func(m string) string {
		indent := kbLayoutRe.FindStringSubmatch(m)[1]
		out := indent + `kb_layout = "` + layout + `",`
		if variant != "" {
			out += "\n" + indent + `kb_variant = "` + variant + `",`
		}
		return out
	})
}

func greetd(ctx context.Context, e *engine.Env) error {
	if err := e.InstallPackages(ctx, "greetd"); err != nil {
		return err
	}
	tpl, err := fsReadFile(e, "installation_folder/greetd/config.toml")
	if err != nil {
		return err
	}
	cfg := strings.ReplaceAll(tpl, "@HOME@", e.Home)
	if err := e.WriteFile(ctx, "/etc/greetd/config.toml", cfg, 0o644); err != nil {
		return err
	}
	// --force replaces the current display manager (sddm, gdm, lightdm...).
	return e.Sudo(ctx, "systemctl", "enable", "--force", "greetd.service")
}

func zram(ctx context.Context, e *engine.Env) error {
	if err := e.InstallPackages(ctx, "zram"); err != nil {
		return err
	}
	conf := "[zram0]\nzram-size = ram / 2\ncompression-algorithm = zstd\nswap-priority = 100\n"
	if err := e.WriteFile(ctx, "/etc/systemd/zram-generator.conf", conf, 0o644); err != nil {
		return err
	}
	if err := e.WriteFile(ctx, "/etc/sysctl.d/99-swappiness.conf", "vm.swappiness=90\n", 0o644); err != nil {
		return err
	}
	if err := e.Sudo(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := e.Sudo(ctx, "systemctl", "start", "systemd-zram-setup@zram0.service"); err != nil {
		return err
	}
	return e.Sudo(ctx, "sysctl", "--system")
}

func swapfile(ctx context.Context, e *engine.Env) error {
	const path = "/swapfile"
	if _, err := os.Stat(path); err == nil {
		e.Log("/swapfile already exists")
		return nil
	}
	if out, err := e.Query(ctx, "df", "--output=avail", "-B1G", "/"); err == nil {
		f := strings.Fields(out)
		var avail int
		if len(f) > 1 {
			fmt.Sscanf(f[1], "%d", &avail)
		}
		if avail < 30 {
			e.Logf("only %dG free: skipping the swapfile", avail)
			return nil
		}
	}
	if out, err := e.Query(ctx, "swapon", "--noheadings", "--show=NAME"); err == nil {
		for _, n := range strings.Fields(out) {
			if !strings.HasPrefix(n, "/dev/zram") {
				e.Logf("swap already configured (%s): skipping the swapfile", n)
				return nil
			}
		}
	}
	if e.Info.RootFS == "f2fs" {
		e.Log("swapfiles are not supported on f2fs: skipping (zram still works)")
		return nil
	}
	var err error
	if e.Info.RootFS == "btrfs" {
		err = e.Sudo(ctx, "btrfs", "filesystem", "mkswapfile", "--size", "8g", path)
	} else {
		if err = e.Sudo(ctx, "fallocate", "-l", "8G", path); err == nil {
			if err = e.Sudo(ctx, "chmod", "600", path); err == nil {
				err = e.Sudo(ctx, "mkswap", path)
			}
		}
	}
	if err != nil {
		return err
	}
	if err := e.Sudo(ctx, "swapon", "--priority", "10", path); err != nil {
		return err
	}
	fstab, _ := os.ReadFile("/etc/fstab")
	if strings.Contains(string(fstab), "\n/swapfile") || strings.HasPrefix(string(fstab), "/swapfile") {
		return nil
	}
	return e.WriteFile(ctx, "/etc/fstab", strings.TrimRight(string(fstab), "\n")+"\n/swapfile none swap defaults,pri=10 0 0\n", 0o644)
}

func dotfiles(ctx context.Context, e *engine.Env) error {
	if err := e.CopyTree("config", filepath.Join(e.Home, ".config")); err != nil {
		return err
	}
	tmux, err := fsReadFile(e, ".tmux.conf")
	if err != nil {
		return err
	}
	dst := filepath.Join(e.Home, ".tmux.conf")
	if e.DryRun {
		e.Log("[dry-run] copy " + dst)
		return nil
	}
	if old, err := os.ReadFile(dst); err == nil && string(old) == tmux {
		return nil
	}
	if _, err := os.Stat(dst); err == nil {
		if err := e.Run(ctx, "cp", "-a", dst, dst+".bak"); err != nil {
			return err
		}
	}
	return os.WriteFile(dst, []byte(tmux), 0o644)
}

func astronvim(ctx context.Context, e *engine.Env) error {
	nvimDir := filepath.Join(e.Home, ".config", "nvim")
	if _, err := os.Stat(filepath.Join(nvimDir, "lua", "lazy_setup.lua")); err == nil {
		e.Log("AstroNvim is already installed")
		return nil
	}
	if _, err := os.Stat(nvimDir); err == nil {
		bak := fmt.Sprintf("%s.bak.%d", nvimDir, time.Now().Unix())
		if err := e.Run(ctx, "mv", nvimDir, bak); err != nil {
			return err
		}
	}
	if err := e.Run(ctx, "git", "clone", "--depth", "1", "https://github.com/AstroNvim/template", nvimDir); err != nil {
		return err
	}
	if err := e.Run(ctx, "rm", "-rf", filepath.Join(nvimDir, ".git")); err != nil {
		return err
	}
	if _, err := exec.LookPath("nvim"); err != nil && !e.DryRun {
		e.Log("nvim is not installed: run the \"CLI tools and fonts\" step, then open nvim to install the plugins")
		return nil
	}
	sctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := e.Run(sctx, "nvim", "--headless", "+Lazy! sync", "+qa"); err != nil {
		e.Log("warning: plugin sync failed; open nvim to retry")
	}
	return nil
}
