package install

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// GPT partition type GUIDs (lowercase) used to recognise other systems.
const (
	guidESP   = "c12a7328-f81f-11d2-ba4b-00a0c93e3c0f"
	guidMSR   = "e3c9e316-0b5c-4db8-817d-f92df00215ae" // Microsoft reserved
	guidWinRE = "de94bba4-06d1-4d40-a16a-bfd50179d6ac" // Windows recovery
)

// Kinds of operating systems found on the disks.
const (
	KindWindows = "windows"
	KindLinux   = "linux"
	KindMacOS   = "macos"
)

// OtherOS is an operating system that already lives on one of the disks.
type OtherOS struct {
	Disk string
	Dev  string // partition that gave it away
	Kind string
	Name string
}

func (o OtherOS) String() string { return fmt.Sprintf("%s (%s)", o.Name, o.Dev) }

// ESPPeeker returns the vendor directories found under EFI/ of an ESP.
type ESPPeeker func(dev string) []string

// genericEFIDirs are EFI directories that do not identify an installed system.
var genericEFIDirs = map[string]bool{"boot": true, "grub": true, "systemd": true, "tools": true, "refind": true}

// DetectOthers looks for other operating systems on the disks, using the
// partition table (types, file systems) and, for each EFI system partition,
// the vendor folders in EFI/. Disks holding the live medium are skipped.
func DetectOthers(disks []Disk, peek ESPPeeker) []OtherOS {
	var out []OtherOS
	for _, d := range disks {
		var live bool
		for _, m := range d.Mounted {
			if strings.HasPrefix(m, "/run/archiso") {
				live = true
			}
		}
		if live {
			continue
		}
		seen := map[string]bool{}
		add := func(dev, kind, name string) {
			if key := kind + name; !seen[key] {
				seen[key] = true
				out = append(out, OtherOS{Disk: d.Path, Dev: dev, Kind: kind, Name: name})
			}
		}
		for _, p := range d.Parts {
			switch {
			case p.PartType == guidMSR || p.PartType == guidWinRE:
				add(p.Path, KindWindows, "Windows")
			case p.FSType == "apfs" || p.FSType == "hfsplus":
				add(p.Path, KindMacOS, "macOS")
			case p.PartType == guidESP && peek != nil:
				for _, dir := range peek(p.Path) {
					switch l := strings.ToLower(dir); {
					case l == "microsoft":
						add(p.Path, KindWindows, "Windows")
					case !genericEFIDirs[l]:
						add(p.Path, KindLinux, dir)
					}
				}
			}
		}
		// A Linux file system with no boot entry found above is reported too:
		// it may be a system or just data, so the name says so.
		hasLinux := false
		for _, o := range out {
			if o.Disk == d.Path && o.Kind == KindLinux {
				hasLinux = true
			}
		}
		if !hasLinux {
			for _, p := range d.Parts {
				switch p.FSType {
				case "ext4", "btrfs", "xfs", "f2fs":
					add(p.Path, KindLinux, "Linux file system ("+p.FSType+")")
				}
			}
		}
	}
	return out
}

// OnDisk filters the systems found on one disk.
func OnDisk(others []OtherOS, disk string) []OtherOS {
	var out []OtherOS
	for _, o := range others {
		if o.Disk == disk {
			out = append(out, o)
		}
	}
	return out
}

// OffDisk returns the systems that are NOT on the given disk.
func OffDisk(others []OtherOS, disk string) []OtherOS {
	var out []OtherOS
	for _, o := range others {
		if o.Disk != disk {
			out = append(out, o)
		}
	}
	return out
}

// HasKind reports whether any of the systems is of the given kind.
func HasKind(others []OtherOS, kind string) bool {
	for _, o := range others {
		if o.Kind == kind {
			return true
		}
	}
	return false
}

// ESPOn returns an EFI system partition of the disk, if it has one.
func ESPOn(d Disk) (string, bool) {
	for _, p := range d.Parts {
		if p.PartType == guidESP {
			return p.Path, true
		}
	}
	return "", false
}

// PeekESP mounts an EFI system partition read-only and lists EFI/. It needs
// root and silently returns nothing otherwise.
func PeekESP(dev string) []string {
	if os.Geteuid() != 0 {
		return nil
	}
	dir, err := os.MkdirTemp("", "esp-")
	if err != nil {
		return nil
	}
	defer os.Remove(dir)
	if exec.Command("mount", "-o", "ro,noexec,nosuid,nodev", dev, dir).Run() != nil {
		return nil
	}
	defer exec.Command("umount", dir).Run()
	ents, err := os.ReadDir(filepath.Join(dir, "EFI"))
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range ents {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

// DetectAll lists the disks and the other systems on them.
func DetectAll(ctx context.Context) ([]Disk, []OtherOS, error) {
	disks, err := ListDisks(ctx)
	if err != nil {
		return nil, nil, err
	}
	return disks, DetectOthers(disks, PeekESP), nil
}

// FreeRegion is a run of unallocated space on a disk, in whole MiB.
type FreeRegion struct{ StartMiB, SizeMiB int }

// ParsePartedFree returns the free regions in the output of
// `parted -m -s DISK unit MiB print free`.
func ParsePartedFree(out string) []FreeRegion {
	var regs []FreeRegion
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSuffix(strings.TrimSpace(line), ";")
		f := strings.Split(line, ":")
		if len(f) < 5 || f[4] != "free" {
			continue
		}
		start, err1 := strconv.ParseFloat(strings.TrimSuffix(f[1], "MiB"), 64)
		end, err2 := strconv.ParseFloat(strings.TrimSuffix(f[2], "MiB"), 64)
		if err1 != nil || err2 != nil {
			continue
		}
		s, e := int(math.Ceil(start)), int(math.Floor(end))
		if e > s {
			regs = append(regs, FreeRegion{StartMiB: s, SizeMiB: e - s})
		}
	}
	sort.SliceStable(regs, func(i, j int) bool { return regs[i].SizeMiB > regs[j].SizeMiB })
	return regs
}

// LargestFree returns the biggest unallocated region of a disk.
func LargestFree(ctx context.Context, disk string) (FreeRegion, error) {
	out, err := exec.CommandContext(ctx, "parted", "-m", "-s", disk, "unit", "MiB", "print", "free").Output()
	if err != nil {
		return FreeRegion{}, fmt.Errorf("parted: %w", err)
	}
	regs := ParsePartedFree(string(out))
	if len(regs) == 0 {
		return FreeRegion{}, fmt.Errorf("no free space on %s", disk)
	}
	return regs[0], nil
}

// FreeNumbers returns the n lowest partition numbers not in use, which is
// what sfdisk assigns to appended partitions.
func FreeNumbers(used []int, n int) []int {
	in := map[int]bool{}
	for _, u := range used {
		in[u] = true
	}
	var out []int
	for i := 1; len(out) < n; i++ {
		if !in[i] {
			out = append(out, i)
		}
	}
	return out
}
