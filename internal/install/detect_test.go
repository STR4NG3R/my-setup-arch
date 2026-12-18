package install

import (
	"reflect"
	"testing"
)

func disk(path string, parts ...Part) Disk { return Disk{Path: path, Parts: parts} }

func TestDetectWindows(t *testing.T) {
	d := disk("/dev/nvme0n1",
		Part{Path: "/dev/nvme0n1p1", PartType: guidESP, FSType: "vfat"},
		Part{Path: "/dev/nvme0n1p2", PartType: guidMSR},
		Part{Path: "/dev/nvme0n1p3", PartType: "ebd0a0a2-b9e5-4433-87c0-68b6b72699c7", FSType: "ntfs"})
	got := DetectOthers([]Disk{d}, func(string) []string { return []string{"Microsoft", "Boot"} })
	if len(got) != 1 || got[0].Kind != KindWindows || got[0].Name != "Windows" {
		t.Fatalf("%+v", got)
	}
}

func TestDetectLinuxFromESP(t *testing.T) {
	d := disk("/dev/sda",
		Part{Path: "/dev/sda1", PartType: guidESP, FSType: "vfat"},
		Part{Path: "/dev/sda2", FSType: "ext4"})
	got := DetectOthers([]Disk{d}, func(string) []string { return []string{"ubuntu", "BOOT", "GRUB", "systemd"} })
	if len(got) != 1 || got[0].Name != "ubuntu" || got[0].Kind != KindLinux {
		t.Fatalf("a named EFI folder wins over the bare ext4 partition: %+v", got)
	}
}

func TestDetectBareLinuxAndData(t *testing.T) {
	d := disk("/dev/sdb", Part{Path: "/dev/sdb1", FSType: "ext4"}, Part{Path: "/dev/sdb2", FSType: "ntfs"})
	got := DetectOthers([]Disk{d}, nil)
	if len(got) != 1 || got[0].Name != "Linux file system (ext4)" {
		t.Fatalf("an NTFS data partition alone is not a system: %+v", got)
	}
}

func TestDetectSkipsLiveMedium(t *testing.T) {
	usb := Disk{Path: "/dev/sdc", Mounted: []string{"/run/archiso/bootmnt"}, Parts: []Part{{Path: "/dev/sdc1", FSType: "ext4"}}}
	if got := DetectOthers([]Disk{usb}, nil); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestOnOffDisk(t *testing.T) {
	o := []OtherOS{{Disk: "/dev/a", Name: "x"}, {Disk: "/dev/b", Name: "y"}}
	if len(OnDisk(o, "/dev/a")) != 1 || OffDisk(o, "/dev/a")[0].Name != "y" {
		t.Fatal("bad split")
	}
}

func TestParsePartedFree(t *testing.T) {
	out := "BYT;\n/tmp/d:40960MiB:file:512:512:gpt::;\n1:0.02MiB:1.00MiB:0.98MiB:free;\n1:1.00MiB:101MiB:100MiB:::boot, esp;\n3:117MiB:12405MiB:12288MiB:::msftdata;\n1:13429MiB:40960MiB:27531MiB:free;\n"
	got := ParsePartedFree(out)
	want := []FreeRegion{{StartMiB: 13429, SizeMiB: 27531}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}

func TestFreeNumbers(t *testing.T) {
	if got := FreeNumbers([]int{1, 2, 4}, 3); !reflect.DeepEqual(got, []int{3, 5, 6}) {
		t.Fatal(got)
	}
}
