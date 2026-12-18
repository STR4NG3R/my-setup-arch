package install

import (
	"strings"
	"testing"
)

const gib = 1024

func TestSuggestedRootPercent(t *testing.T) {
	cases := map[int][2]int{ // disk GiB -> min/max percent that keeps root within 40..120 GiB
		64:   {60, 70},
		465:  {20, 30},
		2000: {5, 7},
	}
	for g, want := range cases {
		p := SuggestedRootPercent(g * gib)
		if p < want[0] || p > want[1] {
			t.Errorf("%d GiB: %d%% not in %v", g, p, want)
		}
	}
}

func TestResolveSuggestedUEFI(t *testing.T) {
	specs := SuggestedLayout(true, 30, true, 0)
	o := LayoutOpts{Disk: "/dev/nvme0n1", UEFI: true, DefaultFS: "ext4", DiskMiB: 500 * gib}
	parts, err := ResolveLayout(specs, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 3 || parts[0].Dev != "/dev/nvme0n1p1" || parts[0].FS != "vfat" || parts[0].Type != "U" {
		t.Fatalf("%+v", parts)
	}
	if parts[1].SizeMiB != 150*gib || parts[1].Mount != "/" {
		t.Fatalf("root %+v", parts[1])
	}
	home := parts[2]
	if !home.Rest || home.Type != "H" || home.SizeMiB != 500*gib-reserveMiB-espMiB-150*gib {
		t.Fatalf("home %+v", home)
	}
	script := SfdiskScript(parts, o)
	if script != "label: gpt\n,1024MiB,U\n,153600MiB,L\n,,H\n" {
		t.Fatalf("script:\n%s", script)
	}
}

func TestResolveBIOSAddsBiosBoot(t *testing.T) {
	ob := LayoutOpts{Disk: "/dev/sda", DefaultFS: "ext4", DiskMiB: 64 * gib}
	parts, err := ResolveLayout(nil, ob)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 || parts[0].Label() != "bios" || parts[1].Dev != "/dev/sda2" || !parts[1].Rest {
		t.Fatalf("%+v", parts)
	}
	if !strings.HasPrefix(SfdiskScript(parts, ob), "label: gpt\n,1MiB,"+biosBootGUID+"\n,,L") {
		t.Fatal(SfdiskScript(parts, ob))
	}
}

func TestResolveErrors(t *testing.T) {
	big := []PartSpec{{Mount: "/boot", SizeMiB: espMiB}, {Mount: "/", SizeMiB: 50 * gib}, {Mount: "/home"}}
	if _, err := ResolveLayout(big, LayoutOpts{Disk: "/dev/sda", UEFI: true, DefaultFS: "ext4", DiskMiB: 40 * gib}); err == nil {
		t.Fatal("must not fit")
	}
	small := []PartSpec{{Mount: "/boot", SizeMiB: espMiB}, {Mount: "/", SizeMiB: 4 * gib}}
	if _, err := ResolveLayout(small, LayoutOpts{Disk: "/dev/sda", UEFI: true, DefaultFS: "ext4", DiskMiB: 100 * gib}); err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatalf("root too small: %v", err)
	}
	f2 := []PartSpec{{Mount: "/", FS: "f2fs"}}
	if _, err := ResolveLayout(f2, LayoutOpts{Disk: "/dev/sda", DefaultFS: "ext4", DiskMiB: 100 * gib}); err == nil {
		t.Fatal("f2fs root on BIOS must be rejected")
	}
}

func TestValidateLayout(t *testing.T) {
	bad := [][]PartSpec{
		nil,
		{{Mount: "/home"}},           // no root
		{{Mount: "/"}, {Mount: "/"}}, // duplicate
		{{Mount: "/"}, {Mount: "/home", SizeMiB: 1024}},            // rest not last
		{{Mount: "/", Percent: 70}, {Mount: "/home", Percent: 40}}, // > 100%
		{{Mount: "../x"}, {Mount: "/"}},                            // bad path
		{{Mount: "/", FS: "ntfs"}},                                 // bad fs
	}
	for i, l := range bad {
		if ValidateLayout(l, false) == nil {
			t.Errorf("case %d should be invalid: %+v", i, l)
		}
	}
	if ValidateLayout([]PartSpec{{Mount: "/"}}, true) == nil {
		t.Error("UEFI without /boot must be invalid")
	}
	ok := []PartSpec{{Mount: "/boot", SizeMiB: 1024}, {Mount: "swap", SizeMiB: 4096}, {Mount: "swap", SizeMiB: 4096}, {Mount: "/", Percent: 30}, {Mount: "/home"}}
	if err := ValidateLayout(ok, true); err != nil {
		t.Fatal(err)
	}
}

func TestMountOrder(t *testing.T) {
	parts := []Partition{{Mount: "/home/x"}, {Mount: "swap"}, {Mount: "/boot"}, {Mount: "/home"}, {Mount: "/"}}
	var got []string
	for _, p := range MountOrder(parts) {
		got = append(got, p.Mount)
	}
	if strings.Join(got, ",") != "/,/boot,/home,/home/x" {
		t.Fatalf("%v", got)
	}
}
