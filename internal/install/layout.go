package install

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Layout constants, in MiB.
const (
	espMiB      = 1024
	minESPMiB   = 300
	minRootMiB  = 8 * 1024
	minRestMiB  = 512
	reserveMiB  = 4 // GPT backup header + alignment slack
	biosBootMiB = 1
)

// PartSpec is one partition as the user describes it. Size is SizeMiB if set,
// else Percent of the whole disk; with neither, the partition takes the rest
// of the disk (allowed on the last one only).
type PartSpec struct {
	Mount   string `json:"mount"`        // "/", "/home", "/boot" (the ESP on UEFI), "swap", ...
	FS      string `json:"fs,omitempty"` // empty = the config's default file system
	SizeMiB int    `json:"size_mib,omitempty"`
	Percent int    `json:"percent,omitempty"`
}

// Partition is a resolved partition.
type Partition struct {
	Dev     string
	Mount   string // "" for the BIOS boot partition, "swap" for swap
	FS      string // vfat, ext4, btrfs, xfs, f2fs, swap, "" (BIOS boot)
	Type    string // sfdisk partition type
	SizeMiB int    // for the rest partition: what is left
	Rest    bool   // takes the remaining space
	Format  bool
}

// Label is a short name for graphs: the mount point, or "swap"/"bios".
func (p Partition) Label() string {
	switch {
	case p.Mount == "" && p.Type == biosBootGUID:
		return "bios"
	case p.Mount == "":
		return "?"
	}
	return p.Mount
}

var mountRe = regexp.MustCompile(`^/[A-Za-z0-9/_.-]*$`)

// MountPresets are the mount points the graphical editor offers.
var MountPresets = []string{"/", "/home", "/var", "/opt", "/srv", "swap"}

// DefaultLayout is the minimal layout: the ESP on UEFI plus a root that takes
// the whole disk.
func DefaultLayout(uefi bool) []PartSpec {
	l := []PartSpec{{Mount: "/"}}
	if uefi {
		l = append([]PartSpec{{Mount: "/boot", SizeMiB: espMiB}}, l...)
	}
	return l
}

// SuggestedRootPercent proposes how much of the disk goes to "/" when /home
// is separate: 35%, but never under 40 GiB nor over 120 GiB.
func SuggestedRootPercent(diskMiB int) int {
	root := diskMiB * 35 / 100
	root = min(max(root, 40*1024), 120*1024)
	pct := (root*100 + diskMiB/2) / max(diskMiB, 1)
	return min(max(pct, 5), 90)
}

// SuggestedSwapMiB proposes a swap partition size: the RAM size between 2
// and 8 GiB (enough to swap, and to hibernate on small machines), rounded up
// to whole GiB. Small disks get none.
func SuggestedSwapMiB(ramMiB, diskMiB int) int {
	if diskMiB < 32*1024 {
		return 0
	}
	g := (min(max(ramMiB, 2048), 8192) + 1023) / 1024
	return g * 1024
}

// SuggestedLayout is the recommended layout: the ESP (when esp is set), swap
// (when swapMiB > 0), root as rootPercent of the disk and /home with the
// rest. Without home, root takes everything left.
func SuggestedLayout(esp bool, rootPercent int, home bool, swapMiB int) []PartSpec {
	var l []PartSpec
	if esp {
		l = append(l, PartSpec{Mount: "/boot", SizeMiB: espMiB})
	}
	if swapMiB > 0 {
		l = append(l, PartSpec{Mount: "swap", SizeMiB: swapMiB})
	}
	if home {
		return append(l, PartSpec{Mount: "/", Percent: rootPercent}, PartSpec{Mount: "/home"})
	}
	return append(l, PartSpec{Mount: "/"})
}

// ValidateLayout checks the structure of a layout, without knowing the disk.
// needESP requires the EFI system partition on /boot (UEFI wipe layouts).
func ValidateLayout(specs []PartSpec, needESP bool) error {
	if len(specs) == 0 {
		return errors.New("the layout has no partitions")
	}
	var errs []error
	add := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	seen := map[string]bool{}
	pct, rest := 0, 0
	for i, s := range specs {
		if s.Mount != "swap" && !mountRe.MatchString(s.Mount) {
			add("invalid mount point %q", s.Mount)
		}
		if s.Mount != "swap" && seen[s.Mount] {
			add("mount point %s is used twice", s.Mount)
		}
		seen[s.Mount] = true
		if s.FS != "" && !contains(FileSystems, s.FS) {
			add("invalid file system %q for %s", s.FS, s.Mount)
		}
		if s.SizeMiB < 0 || s.Percent < 0 || s.Percent > 100 {
			add("invalid size for %s", s.Mount)
		}
		pct += s.Percent
		if s.SizeMiB == 0 && s.Percent == 0 {
			rest++
			if i != len(specs)-1 {
				add("only the last partition can take the rest of the disk (%s)", s.Mount)
			}
		}
	}
	if !seen["/"] {
		add("there must be a root partition (/)")
	}
	if needESP && !seen["/boot"] {
		add("UEFI needs the EFI system partition mounted on /boot")
	}
	if pct > 100 {
		add("percentages add up to %d%%", pct)
	}
	if rest > 1 {
		add("more than one partition takes the rest of the disk")
	}
	return errors.Join(errs...)
}

// LayoutOpts says where and how a layout is resolved.
type LayoutOpts struct {
	Disk      string
	UEFI      bool
	DefaultFS string
	DiskMiB   int // the whole disk, or the free region in Append mode
	// Append places the partitions in free space next to existing ones (dual
	// boot): the ESP already exists, no BIOS boot partition is added and the
	// first partition starts at StartMiB. Nums are the partition numbers sfdisk
	// will assign; missing ones default to 1, 2, 3...
	Append   bool
	StartMiB int
	Nums     []int
}

func sfdiskType(p Partition) string {
	switch {
	case p.FS == "swap":
		return "S"
	case p.FS == "vfat":
		return "U"
	case p.Mount == "/home":
		return "H"
	}
	return "L"
}

// ResolveLayout turns a layout into concrete partitions. On BIOS (and not in
// Append mode) it prepends the BIOS boot partition GRUB needs on GPT.
func ResolveLayout(specs []PartSpec, o LayoutOpts) ([]Partition, error) {
	if len(specs) == 0 && !o.Append {
		specs = DefaultLayout(o.UEFI)
	}
	if err := ValidateLayout(specs, o.UEFI && !o.Append); err != nil {
		return nil, err
	}
	var parts []Partition
	if !o.UEFI && !o.Append {
		parts = append(parts, Partition{Type: biosBootGUID, SizeMiB: biosBootMiB})
	}
	for _, s := range specs {
		p := Partition{Mount: s.Mount, FS: s.FS, Format: true}
		switch {
		case s.Mount == "swap":
			p.FS = "swap"
		case s.Mount == "/boot" && o.UEFI && !o.Append:
			p.FS = "vfat"
		case p.FS == "":
			p.FS = o.DefaultFS
		}
		switch {
		case s.SizeMiB > 0:
			p.SizeMiB = s.SizeMiB
		case s.Percent > 0:
			p.SizeMiB = o.DiskMiB * s.Percent / 100
		default:
			p.Rest = true
		}
		p.Type = sfdiskType(p)
		parts = append(parts, p)
	}
	fixed := 0
	for _, p := range parts {
		if !p.Rest {
			fixed += p.SizeMiB
		}
	}
	avail := o.DiskMiB - reserveMiB
	if fixed >= avail {
		return nil, fmt.Errorf("the layout needs %d MiB but only %d MiB are available", fixed, avail)
	}
	for i := range parts {
		p := &parts[i]
		if p.Rest {
			p.SizeMiB = avail - fixed
			if p.SizeMiB < minRestMiB {
				return nil, fmt.Errorf("only %d MiB are left for %s", p.SizeMiB, p.Label())
			}
		}
		switch {
		case p.Mount == "/" && p.SizeMiB < minRootMiB:
			return nil, fmt.Errorf("the root partition needs at least %d GiB", minRootMiB/1024)
		case p.FS == "vfat" && p.SizeMiB < minESPMiB:
			return nil, fmt.Errorf("the EFI partition needs at least %d MiB", minESPMiB)
		case p.FS == "f2fs" && p.Mount == "/" && !o.UEFI:
			return nil, errors.New("f2fs as root needs UEFI: GRUB must read the kernel from the EFI partition")
		}
		n := i + 1
		if o.Append && i < len(o.Nums) {
			n = o.Nums[i]
		}
		p.Dev = PartName(o.Disk, n)
	}
	return parts, nil
}

// SfdiskScript renders the partition table for sfdisk. In Append mode there
// is no new table: the first partition gets an explicit start so it lands in
// the free region and not in some earlier gap.
func SfdiskScript(parts []Partition, o LayoutOpts) string {
	var b strings.Builder
	if !o.Append {
		b.WriteString("label: gpt\n")
	}
	for i, p := range parts {
		size := ""
		if !p.Rest {
			size = fmt.Sprintf("%dMiB", p.SizeMiB)
		}
		switch {
		case o.Append && i == 0:
			fmt.Fprintf(&b, "start=%dMiB,size=%s,type=%s\n", o.StartMiB, size, p.Type)
		case o.Append:
			fmt.Fprintf(&b, "size=%s,type=%s\n", size, p.Type)
		default:
			fmt.Fprintf(&b, ",%s,%s\n", size, p.Type)
		}
	}
	return b.String()
}

// ManualParts describes the partitions chosen in manual mode: nothing is
// created, only root (and optionally the ESP) are formatted.
func (c Config) ManualParts(uefi bool) []Partition {
	var parts []Partition
	if uefi {
		parts = append(parts, Partition{Dev: c.EFIPart, Mount: c.ESPMount(uefi), FS: "vfat", Type: "U", Format: c.FormatEFI})
	}
	return append(parts, Partition{Dev: c.RootPart, Mount: "/", FS: c.FS, Type: "L", Format: true})
}

// MountOrder returns the mountable partitions, shallowest mount point first
// (so "/" comes before "/home" and "/home/x").
func MountOrder(parts []Partition) []Partition {
	var out []Partition
	for _, p := range parts {
		if strings.HasPrefix(p.Mount, "/") {
			out = append(out, p)
		}
	}
	depth := func(m string) int {
		if m == "/" {
			return 0
		}
		return strings.Count(m, "/")
	}
	sort.SliceStable(out, func(i, j int) bool { return depth(out[i].Mount) < depth(out[j].Mount) })
	return out
}

// FSSet returns the distinct file systems in use (for their userspace tools).
func FSSet(parts []Partition) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range parts {
		if p.FS != "" && !seen[p.FS] {
			seen[p.FS] = true
			out = append(out, p.FS)
		}
	}
	return out
}
