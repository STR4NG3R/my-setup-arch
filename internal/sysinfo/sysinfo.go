// Package sysinfo detects the hardware and environment the installer runs on.
package sysinfo

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Info describes the running machine.
type Info struct {
	ArchLike  bool     // /etc/os-release says Arch or Arch-based
	Live      bool     // booted from the Arch ISO (archiso)
	UEFI      bool     // booted in UEFI mode
	CPUVendor string   // "intel", "amd" or ""
	CPUModel  string   //
	V3, V4    bool     // x86-64-v3 / v4 capable CPU
	GPUs      []string // subset of "nvidia", "amd", "intel"
	Bluetooth bool
	RootFS    string // filesystem type of /
	RAMMiB    int    // installed memory
}

// Detect inspects the current machine. Every probe is best effort.
func Detect() Info {
	var i Info
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		i.ArchLike = ArchLike(string(b))
	}
	i.Live = exists("/run/archiso")
	i.UEFI = exists("/sys/firmware/efi")
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		var flags map[string]bool
		i.CPUVendor, i.CPUModel, flags = ParseCPUInfo(string(b))
		i.V3, i.V4 = SupportsV3(flags), SupportsV4(flags)
	}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		i.RAMMiB = ParseMemTotalMiB(string(b))
	}
	i.GPUs = detectGPUs()
	if ents, err := os.ReadDir("/sys/class/bluetooth"); err == nil && len(ents) > 0 {
		i.Bluetooth = true
	}
	if out, err := exec.Command("findmnt", "-no", "FSTYPE", "/").Output(); err == nil {
		i.RootFS = strings.TrimSpace(string(out))
	}
	return i
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// ArchLike reports whether an os-release file describes Arch or a derivative.
func ArchLike(osRelease string) bool {
	for _, line := range strings.Split(osRelease, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		if (k == "ID" && v == "arch") || (k == "ID_LIKE" && strings.Contains(" "+v+" ", " arch ")) {
			return true
		}
	}
	return false
}

// ParseCPUInfo extracts vendor, model name and flags from /proc/cpuinfo.
func ParseCPUInfo(s string) (vendor, model string, flags map[string]bool) {
	flags = map[string]bool{}
	for _, line := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "vendor_id":
			if vendor == "" {
				switch v {
				case "GenuineIntel":
					vendor = "intel"
				case "AuthenticAMD":
					vendor = "amd"
				}
			}
		case "model name":
			if model == "" {
				model = v
			}
		case "flags":
			if len(flags) == 0 {
				for _, f := range strings.Fields(v) {
					flags[f] = true
				}
			}
		}
	}
	return
}

func hasAll(flags map[string]bool, names ...string) bool {
	for _, n := range names {
		if !flags[n] {
			return false
		}
	}
	return true
}

// SupportsV3 reports x86-64-v3 support (AVX2, BMI, FMA, ...).
func SupportsV3(f map[string]bool) bool {
	return hasAll(f, "avx", "avx2", "bmi1", "bmi2", "f16c", "fma", "abm", "movbe", "xsave")
}

// SupportsV4 reports x86-64-v4 support (AVX-512 subset on top of v3).
func SupportsV4(f map[string]bool) bool {
	return SupportsV3(f) && hasAll(f, "avx512f", "avx512bw", "avx512cd", "avx512dq", "avx512vl")
}

var cardRe = regexp.MustCompile(`^card\d+$`)

func detectGPUs() []string {
	seen := map[string]bool{}
	var out []string
	matches, _ := filepath.Glob("/sys/class/drm/card*/device/vendor")
	for _, m := range matches {
		if !cardRe.MatchString(filepath.Base(filepath.Dir(filepath.Dir(m)))) {
			continue
		}
		b, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		v := GPUVendor(strings.TrimSpace(string(b)))
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// GPUVendor maps a PCI vendor id (e.g. "0x10de") to a vendor name.
func GPUVendor(id string) string {
	switch strings.ToLower(id) {
	case "0x10de":
		return "nvidia"
	case "0x1002", "0x1022":
		return "amd"
	case "0x8086":
		return "intel"
	}
	return ""
}

// ParseMemTotalMiB reads MemTotal (kB) from /proc/meminfo text and returns MiB.
func ParseMemTotalMiB(meminfo string) int {
	for _, l := range strings.Split(meminfo, "\n") {
		if v, ok := strings.CutPrefix(l, "MemTotal:"); ok {
			var kb int
			fmt.Sscanf(strings.TrimSpace(v), "%d", &kb)
			return kb / 1024
		}
	}
	return 0
}
