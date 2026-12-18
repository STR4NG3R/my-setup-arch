package install

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// Part is a partition (or any child block device) of a Disk.
type Part struct {
	Num         int    // partition number (from the device name)
	PartType    string // GPT type GUID, lowercase
	PartLabel   string
	Path        string
	Size        string
	FSType      string
	Label       string
	MountPoints []string
}

// Disk is a whole block device.
type Disk struct {
	Path      string
	Size      string
	Bytes     int64
	Model     string
	Removable bool
	Parts     []Part
	// Live is true when the disk holds the running ISO or any mounted
	// filesystem, so it must not be wiped.
	Live bool
	// Mounted lists mountpoints in use on this disk.
	Mounted []string
}

// MiB returns the disk size in MiB.
func (d Disk) MiB() int { return int(d.Bytes / (1024 * 1024)) }

// Label returns a one-line description for pickers.
func (d Disk) Label() string {
	m := strings.TrimSpace(d.Model)
	if m == "" {
		m = "disk"
	}
	s := fmt.Sprintf("%s  %s  %s", d.Path, d.Size, m)
	if d.Removable {
		s += "  (removable)"
	}
	if d.Live {
		s += "  [IN USE]"
	}
	return s
}

type flexBool bool

func (b *flexBool) UnmarshalJSON(d []byte) error {
	switch strings.Trim(string(d), `"`) {
	case "true", "1":
		*b = true
	default:
		*b = false
	}
	return nil
}

// flexStr accepts a JSON string or number (lsblk -b prints sizes as numbers).
type flexStr string

func (s *flexStr) UnmarshalJSON(d []byte) error {
	*s = flexStr(strings.Trim(string(d), `"`))
	return nil
}

type lsblkDev struct {
	Path        string     `json:"path"`
	Size        flexStr    `json:"size"`
	Model       *string    `json:"model"`
	Type        string     `json:"type"`
	RM          flexBool   `json:"rm"`
	FSType      *string    `json:"fstype"`
	Label       *string    `json:"label"`
	PartType    *string    `json:"parttype"`
	PartLabel   *string    `json:"partlabel"`
	MountPoints []*string  `json:"mountpoints"`
	Children    []lsblkDev `json:"children"`
}

// ParseLsblk parses `lsblk -J -o PATH,SIZE,MODEL,TYPE,RM,FSTYPE,LABEL,MOUNTPOINTS`.
func ParseLsblk(data []byte) ([]Disk, error) {
	var doc struct {
		Devs []lsblkDev `json:"blockdevices"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var out []Disk
	for _, d := range doc.Devs {
		if d.Type != "disk" || strings.HasPrefix(d.Path, "/dev/zram") || strings.HasPrefix(d.Path, "/dev/ram") {
			continue
		}
		disk := Disk{Path: d.Path, Size: string(d.Size), Removable: bool(d.RM)}
		disk.Bytes, _ = strconv.ParseInt(string(d.Size), 10, 64)
		if d.Model != nil {
			disk.Model = *d.Model
		}
		var walk func(devs []lsblkDev, top bool)
		walk = func(devs []lsblkDev, top bool) {
			for _, c := range devs {
				p := Part{Path: c.Path, Size: string(c.Size), FSType: str(c.FSType), Label: str(c.Label),
					PartType: strings.ToLower(str(c.PartType)), PartLabel: str(c.PartLabel), Num: partNum(c.Path)}
				for _, m := range c.MountPoints {
					if m != nil && *m != "" {
						p.MountPoints = append(p.MountPoints, *m)
						disk.Mounted = append(disk.Mounted, *m)
					}
				}
				if c.Type == "part" {
					disk.Parts = append(disk.Parts, p)
				}
				walk(c.Children, false)
			}
		}
		for _, m := range d.MountPoints {
			if m != nil && *m != "" {
				disk.Mounted = append(disk.Mounted, *m)
			}
		}
		walk(d.Children, true)
		for _, m := range disk.Mounted {
			// /mnt is where this installer mounts the target, so a previous
			// aborted run does not lock the disk; the ISO itself is protected.
			if m != "/mnt" && !strings.HasPrefix(m, "/mnt/") {
				disk.Live = true
			}
		}
		out = append(out, disk)
	}
	return out, nil
}

func str(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ListDisks returns the block devices of type disk, excluding loop/rom.
func ListDisks(ctx context.Context) ([]Disk, error) {
	out, err := exec.CommandContext(ctx, "lsblk", "-J", "-b", "-o",
		// NAME must be selected or lsblk prints a flat list without children.
		"NAME,PATH,SIZE,MODEL,TYPE,RM,FSTYPE,LABEL,PARTTYPE,PARTLABEL,MOUNTPOINTS").Output()
	if err != nil {
		return nil, fmt.Errorf("lsblk: %w", err)
	}
	disks, err := ParseLsblk(out)
	if err != nil {
		return nil, err
	}
	for i := range disks {
		disks[i].Size = humanSize(disks[i].Size)
		for j := range disks[i].Parts {
			disks[i].Parts[j].Size = humanSize(disks[i].Parts[j].Size)
		}
	}
	return disks, nil
}

func humanSize(b string) string {
	var n float64
	if _, err := fmt.Sscanf(b, "%f", &n); err != nil || strings.ContainsAny(b, "GMKTgmkt") {
		return b
	}
	units := []string{"B", "K", "M", "G", "T"}
	i := 0
	for n >= 1024 && i < len(units)-1 {
		n /= 1024
		i++
	}
	return fmt.Sprintf("%.1f%s", n, units[i])
}

// MountedOn returns the mount points whose source device is the given disk or
// one of its partitions, from the text of /proc/mounts or /proc/swaps. It is
// an independent check of the lsblk-based one.
func MountedOn(procFile, disk string) []string {
	var out []string
	for _, line := range strings.Split(procFile, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !strings.HasPrefix(f[0], disk) {
			continue
		}
		rest := strings.TrimPrefix(f[0], disk)
		if rest != "" && !partSuffix.MatchString(rest) {
			continue // e.g. /dev/sda vs /dev/sdab1
		}
		out = append(out, f[1])
	}
	return out
}

var partSuffix = regexp.MustCompile(`^p?\d+$`)

// FindDisk returns the disk with the given path.
func FindDisk(disks []Disk, path string) (Disk, bool) {
	for _, d := range disks {
		if d.Path == path {
			return d, true
		}
	}
	return Disk{}, false
}

var numRe = regexp.MustCompile(`(\d+)$`)

// partNum extracts the partition number from a device path (/dev/sda3 -> 3).
func partNum(path string) int {
	if m := numRe.FindStringSubmatch(path); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}
