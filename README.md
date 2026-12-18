# My Arch Setup — Hyprland

_I made this repo because I don't like wasting time downloading and copying config files._

> Post-installation script for **Arch-based** distros. I recommend Arch or Artix Linux
> because they stay **debloated**.

---

## Philosophy

This dotfile is built around one idea: **make the most of your screen real estate**.

- **Edge-to-edge tiling** — zero gaps, zero borders, zero rounding. Every pixel
  is used by a window, not by decoration. The `dwindle` layout splits space
  automatically so you never drag or resize by hand.
- **Per-monitor workspaces with relative numbering** — `SUPER + <key>` always
  takes you to the *local* workspace of the monitor your cursor is on, so a
  multi-monitor setup feels like several independent, full-screen desktops.
- **Lightweight and optimized** — a Wayland stack (Hyprland + PipeWire + SwayNC)
  with no heavyweight DE running in the background. Idle/lock are handled by
  `hypridle`/`hyprlock`, and the bar/scripts poll only what they need.

The result is a fast, keyboard-driven rice where the content fills the display
and the chrome gets out of the way.

![Hyprland rice — btop, fastfetch and Neovim](/img/hyprland-1.png)

![Hyprland rice — fastfetch, lazygit and yazi](/img/hyprland-2.png)

---

## Components

| Role                | Tool                             |
| ------------------- | -------------------------------- |
| Compositor          | hyprland                         |
| Status bar          | waybar                           |
| Notifications       | swaync                           |
| Lock / idle         | hyprlock + hypridle              |
| Launchers           | fuzzel / wofi                    |
| Wallpaper           | swww + waypaper                  |
| Clipboard           | cliphist + wl-clipboard          |
| Screenshots         | grim + slurp                     |
| Audio               | pipewire + pamixer + pavucontrol |
| Media control       | playerctl                        |
| Brightness          | light                            |
| OCR (screen → text) | tesseract (spa + eng)            |
| Terminal / editor   | kitty + AstroNvim                |
| Shell               | fish + starship                  |

---

## Features in detail

### Window management
- **Dwindle tiling** with `preserve_split`, no gaps and no borders for a true
  edge-to-edge workflow.
- **Vim-style navigation**: `SUPER + H/J/K/L` to move focus, add `SHIFT` to move
  the window in that direction.
- Toggle **fullscreen** and **floating** per window.
- Mouse bindings for **drag / resize / center** while holding `SUPER`.

### Multi-monitor
- Workspaces are grouped per monitor (`base = index × 10`), e.g. left monitor gets
  `1–9`, center `11–19`, right `21–29`.
- Bindings are **relative to the monitor under the cursor** — the same keys work
  the same way on every screen.
- **Dynamic rebalancing**: when a monitor is unplugged its windows move to a
  neighbour; when one is plugged in the numbering is reapplied automatically.

### Waybar with rich tooltips
- **Network** (wired/wifi): hover to see IP, signal strength + dBm, frequency,
  gateway, BSSID and live up/down bandwidth.
- **Battery**: capacity, time-to-empty/full, power draw, health and charge cycles.
- **Memory**: RAM used/total/free **plus swap** usage and percentages.
- **Audio**: active output device, port and volume; scroll to change, right-click
  to mute, click to open `pavucontrol`.
- **CPU** module with a click-to-toggle power/performance mode.
- Per-monitor workspaces widget.

### On-screen feedback
- Volume and brightness changes show a **progress-bar notification** via `swaync`
  (replacing the old dunst-only OSD), so every tweak is visible.
- Media keys (play/pause, next, previous, stop) and mic-mute wired through
  `playerctl` / `pactl`.

### Productivity extras
- **OCR**: `SUPER + SHIFT + 0` lets you select a screen region and copies the
  recognized text (Spanish + English) straight to the clipboard.
- **Clipboard history** with `cliphist` (`SUPER + V`).
- **Window switcher** (`SUPER + TAB`) and a screen-mover helper.
- Three screenshot modes: full to clipboard, region to clipboard, region to file.

### Config layout (`~/.config/hypr/`)

The Hyprland configuration is split into readable Lua modules:

| File            | Purpose                                                   |
| --------------- | --------------------------------------------------------- |
| `hyprland.lua`  | Entry point / orchestrator                                |
| `settings.lua`  | Input, general, decoration, animations, dwindle           |
| `monitors.lua`  | Per-monitor workspaces + dynamic rebalancing              |
| `keybinds.lua`  | System / window / workspace / media / screenshot bindings |
| `apps.lua`      | App launchers by category (`SUPER + ALT + key`)           |
| `rules.lua`     | Window rules                                              |
| `autostart.lua` | Processes started with the session                        |

---

## Key bindings (highlights)

| Keys                             | Action                                 |
| -------------------------------- | -------------------------------------- |
| `SUPER + RETURN`                 | Terminal (kitty)                       |
| `SUPER + Q`                      | Close window                           |
| `SUPER + SPACE`                  | App launcher (fuzzel)                  |
| `SUPER + G`                      | Toggle fullscreen                      |
| `SUPER + SHIFT + SPACE`          | Toggle floating                        |
| `SUPER + H/J/K/L`                | Move focus                             |
| `SUPER + SHIFT + H/J/K/L`        | Move window                            |
| `SUPER + A/S/D/F/U/I/O/P`        | Switch to local workspace              |
| `SUPER + SHIFT + <same>`         | Move window to that workspace          |
| `SUPER + ALT + key`              | Launch app (browser, files, editor…)  |
| `SUPER + V`                      | Clipboard history                      |
| `SUPER + TAB`                    | Window switcher                        |
| `Print`                          | Screenshot (full) → clipboard          |
| `SUPER + SHIFT + Print`          | Screenshot (region) → clipboard        |
| `SUPER + Print`                  | Screenshot (region) → file             |
| `SUPER + SHIFT + 0`              | OCR: select region → text to clipboard |
| Volume / brightness / media keys | With on-screen notifications           |

---

## Usage

Everything is done by one static binary, `arch-setup`, with a terminal UI. It embeds the
package lists and dotfiles, so it does not need this repo at run time.

### Quick install

```bash
curl -fsSL https://raw.githubusercontent.com/STR4NG3R/my-setup-arch/master/install.sh | sh
arch-setup
```

`install.sh` downloads the latest release, checks it against `arch-setup.sha256` and installs
it to `/usr/local/bin` (as root on the ISO, through sudo on an installed system). Set
`ARCH_SETUP_VERSION=v0.1.0` for a specific release or `ARCH_SETUP_INSTALL_DIR=~/.local/bin`
for another directory. To read the script first: download it with `curl -fsSLO …/install.sh`
and run `sh install.sh`.

### From source

```bash
git clone https://github.com/STR4NG3R/my-setup-arch
cd my-setup-arch
make build            # needs Go; or: ./script-install.sh
```

Two modes, chosen by a menu when you run `arch-setup` with no subcommand (the one matching
your environment is preselected; `install` runs on the live USB, `setup` on an installed system):

- **Clean install** from the USB: `arch-setup install`
- **Already installed Arch**: `arch-setup setup` (never touches disks)

![arch-setup: choosing the mode](img/arch-setup-mode.png)

### 1. From the Arch ISO: `arch-setup install`

Boot the official ISO, get online (Ethernet works as is; for WiFi connect first with
`iwctl station wlan0 connect <SSID>`), then install the release binary and run it as root:

```bash
curl -fsSL https://raw.githubusercontent.com/STR4NG3R/my-setup-arch/master/install.sh | sh
arch-setup
```

Or by hand:

```bash
curl -fLO https://github.com/STR4NG3R/my-setup-arch/releases/latest/download/arch-setup
curl -fLO https://github.com/STR4NG3R/my-setup-arch/releases/latest/download/arch-setup.sha256
sha256sum -c arch-setup.sha256 && chmod +x arch-setup && ./arch-setup
```

Offline alternative: copy the binary to a second partition of the USB (for example with
Ventoy), mount it from the ISO and run it; then the built-in WiFi step works too. The wizard asks, one screen at a time:

1. **Keyboard layout**, with a reference keyboard of the highlighted layout. Press Tab to type
   in a test box: the pressed key lights up. On the Linux console the layout is really loaded,
   elsewhere (SSH, a terminal emulator) the keys are translated from your current layout. The
   maps are generated with `xkbcli` at build time (`go generate ./internal/kbdpreview`) and
   embedded, because the Arch ISO has no XKB tools. The **variant** (dead keys, Dvorak,
   Colemak, Mac…, 277 in total) is picked on the same screen with ←/→; it goes to Hyprland and
   to `/etc/X11/xorg.conf.d/00-keyboard.conf` for the other desktops and login screens.
2. **Network**: if there is no Internet it scans WiFi (iwd), asks the password and connects.
   The network is copied to the installed system for NetworkManager.
3. **Time zone**, on a world map with the local time and UTC offset (land from Natural Earth,
   public domain, embedded; positions from tzdata: `zone1970.tab`, `zone.tab` and the aliases in
   `tzdata.zi`; generic zones such as `Etc/GMT+5` go on the equator at their UTC offset). It also picks the closest mirrors with `reflector`, then the CachyOS
   question (see 6), **language/region** (locale) and **hostname**
4. **Disk**, with a graphical preview (a coloured bar of the disk plus a legend):
   - **Suggested layout** (recommended): EFI (or BIOS boot) + root + `/home`, sized by
     percentage. Move the root share with the arrow keys; the default is about 35% of the disk,
     kept between 40 and 120 GiB. Small disks get a single root partition.
   - **Custom layout**: an editor to add or delete partitions, choose mount points
     (`/`, `/home`, `/var`, `/opt`, `/srv`, `swap`), file system per partition, and sizes as a
     fixed amount, a percentage or "the rest". It refuses layouts that do not fit.
   - **Install alongside**: offered when another system is found on the disk (see below).
     It adds partitions in the free space and touches nothing that exists.
   - **Manual (cfdisk)**: keep existing partitions (dual boot or disks with data); pick root and
     EFI, and the EFI partition is kept unless you say otherwise.

   The suggested layout includes a **swap partition** (RAM size, 2 to 8 GiB; `s` toggles it and
   `-`/`+` resize it). The custom editor has a `swap` mount point too.
5. **Default file system** (ext4, btrfs with `@` and `@home` subvolumes, xfs, or f2fs on UEFI)
6. **Packages and kernel**: if the CPU supports x86-64-v3, it suggests the **CachyOS repos**
   (optimized builds). They are added inside the new system right after `pacstrap` and a full
   upgrade replaces the base packages by optimized ones, before the kernel and GRUB are set up.
   Then you pick **one or more kernels** with a checklist (`linux-cachyos` suggested, plus
   `linux-cachyos-lts`, `linux`, `linux-lts`, `linux-zen`); the stock `linux` is always installed
   as a fallback. With several selected, a **boot order** screen lets you move them (`u`/`d` or
   shift+arrows): the first one boots by default and is listed first in GRUB (`GRUB_TOP_LEVEL`
   with a flat menu). GRUB itself decides the order of the rest.
7. **User** (sudo through `wheel`) and passwords; root can stay locked
8. **Review**: nothing touches the disk until you type the target device name

| Keyboard layout, with a live preview | Time zone on a world map |
| --- | --- |
| ![Keyboard step](img/arch-setup-keyboard.png) | ![Time zone step](img/arch-setup-timezone.png) |

Then it runs `pacstrap`, `genfstab`, GRUB, locale/time/keyboard, user creation and enables
NetworkManager, time sync and a weekly `fstrim.timer`. It copies itself to
`/usr/local/bin/arch-setup` in the new system.

Safety: it refuses to run outside the live ISO (override: `--force-not-live`), refuses disks
that have anything mounted (checked with `lsblk` and `/proc/mounts`), and `--dry-run` prints
every command without running it.

#### Optional components, picked while the base installs

After you confirm, the installation starts and a checklist of **optional components** opens
right away; the base system keeps installing behind it (a progress bar and the current step are
shown on top). When the base is ready it waits for you to confirm, then installs your choice:

| Section | Options |
| ------- | ------- |
| Desktop environments | Hyprland (this repo, preselected), KDE Plasma, GNOME, XFCE, Cinnamon |
| Login screen | "none": start the desktop from the console |
| AI | Ollama, with the backend for your GPU (CUDA, Vulkan or CPU) |
| Tools | [sshtui](https://github.com/STR4NG3R/sshtui), a tmux-like SSH connection manager (latest release, checksum verified) |
| Web browsers | Firefox (preselected), LibreWolf, Chromium, Vivaldi, GNOME Web, Falkon, qutebrowser, Tor Browser |
| Multimedia | codecs (preselected), video players (mpv, VLC, Celluloid), music (Strawberry, Rhythmbox, MPD + ncmpcpp), graphics (GIMP, Inkscape, Krita, darktable), video editing (Kdenlive, Shotcut, HandBrake), audio (Audacity, Ardour), OBS Studio, Blender |

Several desktops can be installed; only one login manager is enabled (GDM, then SDDM, then
LightDM, then greetd for Hyprland alone). Hyprland also gets a session entry so any of them can
start it with this repo's config. Choosing a desktop also installs the GPU drivers.

The catalog is plain text in `packages/extras/<section>/<option>.packages` (packages plus
`# title:`, `# desc:`, `# dm:`, `# service:` lines); add a file to add an option. On an
installed system the same options appear, unchecked, in `arch-setup setup` (a new desktop
there does not replace a login manager that is already set up; it prints how to switch).
Unattended installs list the IDs in `"extras"` (see `arch-setup list`).

![The optional components in arch-setup setup, with Tools: sshtui selected](img/arch-setup-setup-sshtui.png)

#### Dual boot

The installer looks at every disk (except the install USB) for other systems: Windows (by its
reserved and recovery partitions and the `EFI/Microsoft` folder), other Linux installs (their
`EFI/<name>` folder or a Linux file system) and macOS. What it does with that:

- **The chosen disk has another system**: "Install alongside" becomes the recommended mode. It
  creates the new partitions in the largest free region (`sfdisk --append`, with an explicit
  start so existing partitions are never touched) and reuses the existing EFI partition. If
  there is not enough free space, shrink the other system first (for Windows: Disk Management).
  UEFI only.
- **Erasing such a disk** is refused unless you confirm by typing `erase <disk>` (or set
  `"wipe_other_systems": true` in an unattended config).
- **Systems that remain** (on other disks, or beside the new one) get `os-prober` enabled so
  GRUB lists them (plus `ntfs-3g` for Windows).
- **A kept EFI partition goes on `/efi`**, not `/boot`: Windows creates a ~100 MB one where
  kernels do not fit, so `/boot` stays on the root file system.

### 2. After the first boot: `arch-setup setup`

Run it as your normal user. It shows a checklist (space to toggle, enter to run):

![arch-setup setup: the post-install checklist](img/arch-setup-setup.png)

| Step | What it does |
| ---- | ------------ |
| repos / upgrade | `Color`, `ParallelDownloads`, multilib; `pacman -Syu` |
| cachyos | CachyOS repos, suggested when the CPU supports x86-64-v3. Runs **before** the upgrade, so the whole system moves to optimized packages |
| cachyos-kernel / cachyos-lts | `linux-cachyos` (suggested) or `linux-cachyos-lts` plus headers; your current kernel stays as a fallback and GRUB is regenerated |
| ucode / gpu / bluetooth | detected from the hardware (NVIDIA uses `nvidia-open-dkms`; hybrid laptops get PRIME) |
| base / cli | base packages, CLI tools and fonts (all from the official repos) |
| paru | optional AUR helper, off by default; nothing in `packages/` needs it |
| shell | fish as login shell |
| **fstrim** | weekly TRIM of SSDs (`fstrim.timer`, catches up after downtime) |
| maintenance | `paccache`, `reflector` and time sync timers |
| gui / hyprland / apps / greetd | desktop packages, configs in `~/.config`, optional login manager |
| extras | every optional component of `packages/extras` (desktops, Ollama, multimedia, sshtui), unchecked |
| zram / swapfile | compressed swap; optional 8G swapfile (btrfs aware, skipped when a swap partition already exists) |
| dotfiles / astronvim | configs (with backups in `~/.config-backup/`) and the official AstroNvim template |

The keyboard picked during install is applied to Hyprland (`kb_layout`).

### Package lists

Packages live in `packages/*.packages`: one or more names per line, `#` for comments
(`base`, `cli`, `hyper`, `gui`, `apps`, `greetd`, `bluetooth`, `zram`, `pacstrap`, `ucode-*`,
`gpu-*`). Every package in these lists comes from the official Arch repos: nothing needs the AUR.
`make check-packages` verifies that against archlinux.org (needs network); `arch-setup list`
also prints a split, but it reads the local sync databases, so repos like CachyOS can make AUR
packages look official. The `paru` step is optional and only for packages you add yourself (the
AUR is built without reviewing the PKGBUILD).

Wallpapers: pick one with `azote` (`SUPER+ALT+A`); it is restored at login from the script azote
saves. The lock screen is a blurred screenshot, so it needs no wallpaper file. Cursor theme:
`capitaine-cursors`.

### Options

```
arch-setup [install|setup|list] [--dry-run] [--yes] [--no-tui] [--only a,b] [--config file.json] [--repo dir]
```

- `--yes` runs the default steps without the menu; `--only repos,base,cli` picks steps by ID.
- `install --config file.json --yes` is an unattended install (keys: see `internal/install/config.go`).
  A custom layout goes in `"layout"`, e.g. `[{"mount":"/boot","size_mib":1024},{"mount":"swap","size_mib":8192},{"mount":"/","percent":30,"fs":"btrfs"},{"mount":"/home"}]`
  (the last entry without a size takes the rest of the disk).
  The file holds passwords, so keep it private and delete it afterwards.
- `--repo dir` uses `packages/` and `config/` from a directory instead of the embedded copy.
- Logs go to `~/.local/state/arch-setup/`.

The old shell installers are kept in `legacy/` for reference.

## Stack

| Software I use |
| -------------- |
| Hyprland       |
| paru           |
| waybar         |
| swaync         |
| AstroNvim      |
| kitty          |
| fish + starship |
