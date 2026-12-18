package install

import (
	"context"
	"github.com/STR4NG3R/my-setup-arch/internal/extras"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/STR4NG3R/my-setup-arch/internal/engine"
	"github.com/STR4NG3R/my-setup-arch/internal/sysinfo"
)

var realCatalog extras.Catalog

func init() {
	var err error
	if realCatalog, err = extras.Load(os.DirFS("../..")); err != nil {
		panic(err)
	}
	// Never touch the real machine in tests.
	diskCheck = func(context.Context, string) error { return nil }
	diskMiB = func(context.Context, string) (int, error) { return 61440, nil }
	detectOthers = func(context.Context) ([]OtherOS, error) { return nil, nil }
}

func goodConfig() Config {
	c := Config{Keymap: "la-latin1", Timezone: "America/Mexico_City", Locale: "es_MX.UTF-8",
		Hostname: "arch-box", Disk: "/dev/nvme0n1", User: "pablo", Password: "s3cret"}
	c.Defaults()
	return c
}

func TestValidate(t *testing.T) {
	if err := goodConfig().Validate(true); err != nil {
		t.Fatal(err)
	}
	bad := goodConfig()
	bad.User, bad.Hostname, bad.Disk, bad.Keymap = "Root!", "-x", "sda; rm -rf /", "a b"
	err := bad.Validate(true)
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, w := range []string{"username", "hostname", "disk", "keyboard"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("missing %q in %v", w, err)
		}
	}
	m := goodConfig()
	m.Mode = ModeManual
	if m.Validate(true) == nil {
		t.Fatal("manual mode needs partitions")
	}
	if m.Validate(false) == nil {
		t.Fatal("manual mode needs root partition even on BIOS")
	}
}

func TestPartName(t *testing.T) {
	if PartName("/dev/sda", 2) != "/dev/sda2" || PartName("/dev/nvme0n1", 1) != "/dev/nvme0n1p1" || PartName("/dev/mmcblk0", 2) != "/dev/mmcblk0p2" {
		t.Fatal("bad partition names")
	}
}

const lsblkSample = `{"blockdevices":[
 {"path":"/dev/sda","size":512110190592,"model":"Samsung SSD","type":"disk","rm":false,"fstype":null,"label":null,"mountpoints":[null],
  "children":[{"path":"/dev/sda1","size":1073741824,"model":null,"type":"part","rm":false,"fstype":"vfat","label":"EFI","mountpoints":["/mnt/boot"]}]},
 {"path":"/dev/sdb","size":"8000000000","model":"USB","type":"disk","rm":"1","fstype":null,"label":null,"mountpoints":[null],
  "children":[{"path":"/dev/sdb1","size":"7000000000","model":null,"type":"part","rm":"1","fstype":"iso9660","label":"ARCH","mountpoints":["/run/archiso/bootmnt"]}]},
 {"path":"/dev/loop0","size":1,"model":null,"type":"loop","rm":false,"fstype":null,"label":null,"mountpoints":[null]}]}`

func TestParseLsblk(t *testing.T) {
	d, err := ParseLsblk([]byte(lsblkSample))
	if err != nil || len(d) != 2 {
		t.Fatalf("err=%v disks=%v", err, d)
	}
	if d[0].Live {
		t.Error("/mnt mounts must not lock the disk")
	}
	if !d[1].Live || !d[1].Removable {
		t.Error("the ISO medium must be flagged live+removable")
	}
	if len(d[0].Parts) != 1 || d[0].Parts[0].FSType != "vfat" {
		t.Errorf("parts: %+v", d[0].Parts)
	}
}

func TestParseNetworks(t *testing.T) {
	out := "\x1b[0m                    Available networks\n----------------------\n      Network name      Security   Signal\n----------------------\n  > Casa 5G            psk        ****\n    Cafe  Libre        open       **\n"
	n := ParseNetworks(out)
	if len(n) != 2 || n[0].SSID != "Casa 5G" || n[0].Security != "psk" || n[1].SSID != "Cafe  Libre" || n[1].Security != "open" {
		t.Fatalf("%+v", n)
	}
}

func TestLocales(t *testing.T) {
	gen := "#  comment\n#en_US.UTF-8 UTF-8\n#es_MX.UTF-8 UTF-8\n#es_MX ISO-8859-1\nen_GB.UTF-8 UTF-8\n"
	got := ParseLocales(gen)
	if strings.Join(got, ",") != "en_GB.UTF-8,en_US.UTF-8,es_MX.UTF-8" {
		t.Fatalf("%v", got)
	}
	out := EnableLocale(gen, "es_MX.UTF-8")
	if !strings.Contains(out, "\nes_MX.UTF-8 UTF-8\n") || !strings.Contains(out, "#es_MX ISO-8859-1") || !strings.Contains(out, "#en_US.UTF-8 UTF-8") {
		t.Fatalf("%s", out)
	}
}

func TestNMConnection(t *testing.T) {
	s := NMConnection("Casa", "pw")
	if !strings.Contains(s, "ssid=Casa") || !strings.Contains(s, "psk=pw") || !strings.Contains(s, "uuid=") {
		t.Fatal(s)
	}
	if strings.Contains(NMConnection("Open", ""), "wifi-security") {
		t.Fatal("open network must not have security section")
	}
}

// The whole plan must run in dry-run mode and never log a password.
func TestPlanDryRun(t *testing.T) {
	diskCheck = func(context.Context, string) error { return nil }
	diskMiB = func(context.Context, string) (int, error) { return 61440, nil }
	for _, uefi := range []bool{true, false} {
		for _, fs := range FileSystems {
			if fs == "f2fs" && !uefi {
				continue // f2fs is UEFI-only
			}
			c := goodConfig()
			c.FS = fs
			info := sysinfo.Info{UEFI: uefi, CPUVendor: "amd"}
			env := engine.NewEnv(fstest.MapFS{"packages/pacstrap.packages": {Data: []byte("base sudo\n")}}, true, info)
			var log []string
			failed := engine.Run(context.Background(), env, Steps(c, info, "/tmp/arch-setup", realCatalog, nil), func(ev engine.Event) {
				if ev.Kind == engine.EvLog {
					log = append(log, ev.Line)
				}
			})
			all := strings.Join(log, "\n")
			if len(failed) != 0 {
				t.Fatalf("uefi=%v fs=%s failed=%v\n%s", uefi, fs, failed, all)
			}
			if strings.Contains(all, "s3cret") {
				t.Fatal("password leaked into the log")
			}
			for _, w := range []string{"sfdisk", "pacstrap -K /mnt base sudo linux amd-ucode", "grub-mkconfig", "fstrim.timer", "umount -R /mnt"} {
				if !strings.Contains(all, w) {
					t.Errorf("uefi=%v fs=%s: missing %q", uefi, fs, w)
				}
			}
		}
	}
}

func TestMountedOn(t *testing.T) {
	proc := "/dev/sda1 /home ext4 rw 0 0\n/dev/sdab1 /x ext4 rw 0 0\n/dev/nvme0n1p2 / ext4 rw 0 0\n/dev/sda2 /mnt btrfs rw 0 0\n/dev/nvme0n1 /y x 0 0\n"
	if got := MountedOn(proc, "/dev/sda"); len(got) != 2 || got[0] != "/home" || got[1] != "/mnt" {
		t.Fatalf("sda: %v", got)
	}
	if got := MountedOn(proc, "/dev/nvme0n1"); len(got) != 2 {
		t.Fatalf("nvme: %v", got)
	}
	if got := MountedOn(proc, "/dev/sdb"); len(got) != 0 {
		t.Fatalf("sdb: %v", got)
	}
}

// Regression: with lsblk's flat output (no NAME column) mounts were missed.
func TestParseLsblkNested(t *testing.T) {
	d, _ := ParseLsblk([]byte(lsblkSample))
	if len(d[1].Mounted) != 1 || d[1].Mounted[0] != "/run/archiso/bootmnt" {
		t.Fatalf("%v", d[1].Mounted)
	}
}

func TestValidateF2fsNeedsUEFI(t *testing.T) {
	c := goodConfig()
	c.FS = "f2fs"
	if c.Validate(true) != nil {
		t.Fatal("f2fs must be valid on UEFI")
	}
	if c.Validate(false) == nil {
		t.Fatal("f2fs must be rejected on BIOS")
	}
}

func TestMkfsPerFileSystem(t *testing.T) {
	diskCheck = func(context.Context, string) error { return nil }
	diskMiB = func(context.Context, string) (int, error) { return 61440, nil }
	want := map[string]string{"ext4": "mkfs.ext4 -F", "btrfs": "mkfs.btrfs -f", "xfs": "mkfs.xfs -f", "f2fs": "mkfs.f2fs -f"}
	pkg := map[string]string{"btrfs": "btrfs-progs", "xfs": "xfsprogs", "f2fs": "f2fs-tools"}
	for fs, cmd := range want {
		c := goodConfig()
		c.FS = fs
		info := sysinfo.Info{UEFI: true}
		env := engine.NewEnv(fstest.MapFS{"packages/pacstrap.packages": {Data: []byte("base\n")}}, true, info)
		var log []string
		engine.Run(context.Background(), env, Steps(c, info, "/tmp/x", realCatalog, nil), func(ev engine.Event) {
			if ev.Kind == engine.EvLog {
				log = append(log, ev.Line)
			}
		})
		all := strings.Join(log, "\n")
		if !strings.Contains(all, cmd) {
			t.Errorf("%s: missing %q", fs, cmd)
		}
		if p, ok := pkg[fs]; ok && !strings.Contains(all, p) {
			t.Errorf("%s: pacstrap should include %s", fs, p)
		}
	}
}

func TestValidateCachyOSKernelNeedsRepo(t *testing.T) {
	c := goodConfig()
	c.Kernels = []string{"linux-cachyos"}
	if c.Validate(true) == nil {
		t.Fatal("a CachyOS kernel without the repo must be rejected")
	}
	c.CachyOS = true
	if err := c.Validate(true); err != nil {
		t.Fatal(err)
	}
}

// With CachyOS: the repo is added inside the new system before the kernel and
// the bootloader, and pacstrap only gets the stock kernel.
func TestPlanCachyOSOrder(t *testing.T) {
	diskCheck = func(context.Context, string) error { return nil }
	diskMiB = func(context.Context, string) (int, error) { return 61440, nil }
	c := goodConfig()
	c.CachyOS, c.Kernels = true, []string{"linux-cachyos"}
	info := sysinfo.Info{UEFI: true, V3: true}
	env := engine.NewEnv(fstest.MapFS{"packages/pacstrap.packages": {Data: []byte("base\n")}}, true, info)
	var log []string
	failed := engine.Run(context.Background(), env, Steps(c, info, "/tmp/x", realCatalog, nil), func(ev engine.Event) {
		if ev.Kind == engine.EvLog {
			log = append(log, ev.Line)
		}
	})
	all := strings.Join(log, "\n")
	if len(failed) != 0 {
		t.Fatalf("failed=%v\n%s", failed, all)
	}
	idx := func(s string) int { return strings.Index(all, s) }
	repo, kern, grub := idx("cachyos-repo.sh"), idx("linux-cachyos linux-cachyos-headers"), idx("grub-install")
	if repo < 0 || kern < 0 || grub < 0 || !(repo < kern && kern < grub) {
		t.Fatalf("wrong order repo=%d kernel=%d grub=%d\n%s", repo, kern, grub, all)
	}
	if strings.Contains(all, "pacstrap -K /mnt base linux-cachyos") || !strings.Contains(all, "pacstrap -K /mnt base linux ") {
		t.Fatalf("pacstrap must install the stock kernel only:\n%s", all)
	}
}

func TestPlanStandardSkipsCachyOS(t *testing.T) {
	diskCheck = func(context.Context, string) error { return nil }
	diskMiB = func(context.Context, string) (int, error) { return 61440, nil }
	c := goodConfig()
	info := sysinfo.Info{UEFI: true}
	env := engine.NewEnv(fstest.MapFS{"packages/pacstrap.packages": {Data: []byte("base\n")}}, true, info)
	skipped := 0
	engine.Run(context.Background(), env, Steps(c, info, "/tmp/x", realCatalog, nil), func(ev engine.Event) {
		if ev.Kind == engine.EvSkip {
			skipped++
		}
	})
	if skipped != 2 { // cachyos, cachyos kernels
		t.Fatalf("expected 2 skipped steps, got %d", skipped)
	}
}

func TestSetGrubVar(t *testing.T) {
	src := "GRUB_DEFAULT=0\n#GRUB_DISABLE_SUBMENU=y\nGRUB_TOP_LEVEL=\"/old\"\n"
	got := SetGrubVar(src, "GRUB_DISABLE_SUBMENU", "y")
	got = SetGrubVar(got, "GRUB_TOP_LEVEL", `"/boot/vmlinuz-linux-zen"`)
	got = SetGrubVar(got, "GRUB_DISABLE_OS_PROBER", "false")
	for _, w := range []string{"\nGRUB_DISABLE_SUBMENU=y\n", `GRUB_TOP_LEVEL="/boot/vmlinuz-linux-zen"`, "GRUB_DISABLE_OS_PROBER=false\n"} {
		if !strings.Contains("\n"+got, w) {
			t.Errorf("missing %q in\n%s", w, got)
		}
	}
	if strings.Contains(got, "#GRUB_DISABLE_SUBMENU") || strings.Contains(got, "/old") {
		t.Fatalf("old lines kept:\n%s", got)
	}
	if again := SetGrubVar(got, "GRUB_DISABLE_SUBMENU", "y"); again != got {
		t.Fatal("not idempotent")
	}
}

func TestValidateKernels(t *testing.T) {
	c := goodConfig()
	c.Kernels = nil
	if c.Validate(true) == nil {
		t.Fatal("need at least one kernel")
	}
	c.Kernels = []string{"linux", "linux"}
	if c.Validate(true) == nil {
		t.Fatal("duplicates must be rejected")
	}
	c.Kernels = []string{"linux-zen", "linux", "linux-lts"}
	if err := c.Validate(true); err != nil {
		t.Fatal(err)
	}
}

// Several kernels: the first goes on top of the GRUB menu, stock kernels go to
// pacstrap, CachyOS ones are installed after the repo exists.
func TestPlanMultipleKernels(t *testing.T) {
	diskCheck = func(context.Context, string) error { return nil }
	diskMiB = func(context.Context, string) (int, error) { return 61440, nil }
	c := goodConfig()
	c.CachyOS, c.Kernels = true, []string{"linux-cachyos", "linux-lts", "linux-cachyos-lts"}
	info := sysinfo.Info{UEFI: true, V3: true}
	env := engine.NewEnv(fstest.MapFS{"packages/pacstrap.packages": {Data: []byte("base\n")}}, true, info)
	var log []string
	failed := engine.Run(context.Background(), env, Steps(c, info, "/tmp/x", realCatalog, nil), func(ev engine.Event) {
		if ev.Kind == engine.EvLog {
			log = append(log, ev.Line)
		}
	})
	all := strings.Join(log, "\n")
	if len(failed) != 0 {
		t.Fatalf("failed=%v\n%s", failed, all)
	}
	for _, w := range []string{"pacstrap -K /mnt base linux-lts ", "linux-cachyos linux-cachyos-headers", "linux-cachyos-lts linux-cachyos-lts-headers", "/etc/default/grub"} {
		if !strings.Contains(all, w) {
			t.Errorf("missing %q\n%s", w, all)
		}
	}
}

func TestPlanCustomLayout(t *testing.T) {
	diskCheck = func(context.Context, string) error { return nil }
	diskMiB = func(context.Context, string) (int, error) { return 512 * 1024, nil }
	c := goodConfig()
	c.Layout = []PartSpec{
		{Mount: "/boot", SizeMiB: 1024},
		{Mount: "swap", SizeMiB: 8192},
		{Mount: "/", FS: "btrfs", Percent: 25},
		{Mount: "/home", FS: "xfs"},
	}
	info := sysinfo.Info{UEFI: true}
	env := engine.NewEnv(fstest.MapFS{"packages/pacstrap.packages": {Data: []byte("base\n")}}, true, info)
	var log []string
	failed := engine.Run(context.Background(), env, Steps(c, info, "/tmp/x", realCatalog, nil), func(ev engine.Event) {
		if ev.Kind == engine.EvLog {
			log = append(log, ev.Line)
		}
	})
	all := strings.Join(log, "\n")
	if len(failed) != 0 {
		t.Fatalf("failed=%v\n%s", failed, all)
	}
	for _, w := range []string{
		"mkfs.fat -F32 /dev/nvme0n1p1", "mkswap /dev/nvme0n1p2", "mkfs.btrfs -f /dev/nvme0n1p3", "mkfs.xfs -f /dev/nvme0n1p4",
		"btrfs subvolume create /mnt/@\n", "mount /dev/nvme0n1p4 /mnt/home", "swapon /dev/nvme0n1p2",
		"btrfs-progs", "xfsprogs",
	} {
		if !strings.Contains(all+"\n", w) {
			t.Errorf("missing %q\n%s", w, all)
		}
	}
	if strings.Contains(all, "subvolume create /mnt/@home") {
		t.Error("@home must not exist when /home is its own partition")
	}
	// root is mounted before anything under it
	if strings.Index(all, "subvol=@ /dev/nvme0n1p3 /mnt") > strings.Index(all, "mount /dev/nvme0n1p4 /mnt/home") {
		t.Error("root must be mounted before /home")
	}
}

func TestManualMode(t *testing.T) {
	diskCheck = func(context.Context, string) error { return nil }
	c := goodConfig()
	c.Mode, c.RootPart, c.EFIPart = ModeManual, "/dev/nvme0n1p5", "/dev/nvme0n1p1"
	info := sysinfo.Info{UEFI: true}
	env := engine.NewEnv(fstest.MapFS{"packages/pacstrap.packages": {Data: []byte("base\n")}}, true, info)
	var log []string
	engine.Run(context.Background(), env, Steps(c, info, "/tmp/x", realCatalog, nil), func(ev engine.Event) {
		if ev.Kind == engine.EvLog {
			log = append(log, ev.Line)
		}
	})
	all := strings.Join(log, "\n")
	if strings.Contains(all, "sfdisk") || strings.Contains(all, "mkfs.fat") {
		t.Fatalf("manual mode must not repartition nor format the ESP by default:\n%s", all)
	}
	if !strings.Contains(all, "mkfs.ext4 -F /dev/nvme0n1p5") || !strings.Contains(all, "mount /dev/nvme0n1p1 /mnt/efi") || !strings.Contains(all, "--efi-directory=/efi") {
		t.Fatalf("\n%s", all)
	}
}

func TestCountryForZone(t *testing.T) {
	tab := "# comment\nMX\t+1924-09909\tAmerica/Mexico_City\tCentral Mexico\nCH,DE,LI\t+4723+00832\tEurope/Zurich\tSwiss time\n"
	if CountryForZone(tab, "America/Mexico_City") != "MX" || CountryForZone(tab, "Europe/Zurich") != "CH" || CountryForZone(tab, "UTC") != "" {
		t.Fatal("bad country lookup")
	}
}

func TestMirrorsStep(t *testing.T) {
	diskCheck = func(context.Context, string) error { return nil }
	diskMiB = func(context.Context, string) (int, error) { return 61440, nil }
	f := filepath.Join(t.TempDir(), "zone1970.tab")
	os.WriteFile(f, []byte("MX\t+1924-09909\tAmerica/Mexico_City\tCentral Mexico\n"), 0o644)
	zoneTab = f
	c := goodConfig()
	info := sysinfo.Info{UEFI: true}
	env := engine.NewEnv(fstest.MapFS{"packages/pacstrap.packages": {Data: []byte("base\n")}}, true, info)
	var log []string
	engine.Run(context.Background(), env, Steps(c, info, "/tmp/x", realCatalog, nil), func(ev engine.Event) {
		if ev.Kind == engine.EvLog {
			log = append(log, ev.Line)
		}
	})
	all := strings.Join(log, "\n")
	m, p := strings.Index(all, "reflector --country MX"), strings.Index(all, "pacstrap")
	if m < 0 || p < 0 || m > p {
		t.Fatalf("mirrors must be chosen before pacstrap:\n%s", all)
	}
}

func runPlan(t *testing.T, c Config, info sysinfo.Info) (string, []engine.Step) {
	t.Helper()
	env := engine.NewEnv(fstest.MapFS{"packages/pacstrap.packages": {Data: []byte("base\n")}}, true, info)
	var log []string
	failed := engine.Run(context.Background(), env, Steps(c, info, "/tmp/x", realCatalog, nil), func(ev engine.Event) {
		if ev.Kind == engine.EvLog || ev.Kind == engine.EvDone && ev.Err != nil {
			line := ev.Line
			if ev.Err != nil {
				line = "ERROR: " + ev.Err.Error()
			}
			log = append(log, line)
		}
	})
	return strings.Join(log, "\n"), failed
}

func TestWipeRefusesDiskWithAnotherSystem(t *testing.T) {
	detectOthers = func(context.Context) ([]OtherOS, error) {
		return []OtherOS{{Disk: "/dev/nvme0n1", Dev: "/dev/nvme0n1p2", Kind: KindWindows, Name: "Windows"}}, nil
	}
	defer func() { detectOthers = func(context.Context) ([]OtherOS, error) { return nil, nil } }()
	c := goodConfig()
	info := sysinfo.Info{UEFI: true}
	all, failed := runPlan(t, c, info)
	if len(failed) == 0 || !strings.Contains(all, "would destroy") || strings.Contains(all, "wipefs") {
		t.Fatalf("must refuse before touching the disk:\n%s", all)
	}
	c.WipeOthers = true
	all, failed = runPlan(t, c, info)
	if len(failed) != 0 || !strings.Contains(all, "wipefs -af /dev/nvme0n1") {
		t.Fatalf("confirmed wipe must run:\n%s", all)
	}
}

func TestOtherDiskSystemKeepsGrubProber(t *testing.T) {
	detectOthers = func(context.Context) ([]OtherOS, error) {
		return []OtherOS{{Disk: "/dev/sdb", Dev: "/dev/sdb1", Kind: KindWindows, Name: "Windows"}}, nil
	}
	defer func() { detectOthers = func(context.Context) ([]OtherOS, error) { return nil, nil } }()
	all, failed := runPlan(t, goodConfig(), sysinfo.Info{UEFI: true})
	if len(failed) != 0 || !strings.Contains(all, "os-prober ntfs-3g") || !strings.Contains(all, "found Windows (/dev/sdb1)") {
		t.Fatalf("Windows on another disk must be kept and detected by GRUB:\n%s", all)
	}
}

func TestAlongside(t *testing.T) {
	freeRegion = func(context.Context, string) (FreeRegion, error) {
		return FreeRegion{StartMiB: 13429, SizeMiB: 100 * 1024}, nil
	}
	existingNums = func(context.Context, string) ([]int, error) { return []int{1, 2, 3, 4}, nil }
	detectOthers = func(context.Context) ([]OtherOS, error) {
		return []OtherOS{{Disk: "/dev/nvme0n1", Dev: "/dev/nvme0n1p1", Kind: KindWindows, Name: "Windows"}}, nil
	}
	defer func() {
		freeRegion = LargestFree
		detectOthers = func(context.Context) ([]OtherOS, error) { return nil, nil }
	}()
	c := goodConfig()
	c.Mode, c.EFIPart, c.FS = ModeAlongside, "/dev/nvme0n1p1", "ext4"
	c.Layout = []PartSpec{{Mount: "swap", SizeMiB: 8192}, {Mount: "/", Percent: 40}, {Mount: "/home"}}
	if err := c.Validate(true); err != nil {
		t.Fatal(err)
	}
	all, failed := runPlan(t, c, sysinfo.Info{UEFI: true})
	if len(failed) != 0 {
		t.Fatalf("failed:\n%s", all)
	}
	for _, w := range []string{
		"sfdisk --append --wipe-partitions always /dev/nvme0n1",
		"mkswap /dev/nvme0n1p5", "mkfs.ext4 -F /dev/nvme0n1p6", "mkfs.ext4 -F /dev/nvme0n1p7",
		"mount /dev/nvme0n1p1 /mnt/efi", "--efi-directory=/efi", "os-prober ntfs-3g",
	} {
		if !strings.Contains(all, w) {
			t.Errorf("missing %q\n%s", w, all)
		}
	}
	for _, bad := range []string{"wipefs", "mkfs.fat", "label: gpt"} {
		if strings.Contains(all, bad) {
			t.Errorf("alongside must not run %q\n%s", bad, all)
		}
	}
}

func TestSfdiskAppendScript(t *testing.T) {
	o := LayoutOpts{Disk: "/dev/sda", UEFI: true, DefaultFS: "ext4", DiskMiB: 100 * gib, Append: true, StartMiB: 13429, Nums: []int{5, 6}}
	parts, err := ResolveLayout([]PartSpec{{Mount: "swap", SizeMiB: 8192}, {Mount: "/"}}, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := SfdiskScript(parts, o); got != "start=13429MiB,size=8192MiB,type=S\nsize=,type=L\n" {
		t.Fatalf("%q", got)
	}
	if parts[0].Dev != "/dev/sda5" || parts[1].Dev != "/dev/sda6" {
		t.Fatalf("%+v", parts)
	}
}

func TestSwapInSuggestedLayout(t *testing.T) {
	l := SuggestedLayout(true, 30, true, 8192)
	if len(l) != 4 || l[1].Mount != "swap" || l[1].SizeMiB != 8192 {
		t.Fatalf("%+v", l)
	}
	if SuggestedSwapMiB(16384, 100*gib) != 8192 || SuggestedSwapMiB(1024, 100*gib) != 2048 || SuggestedSwapMiB(4096, 20*gib) != 0 {
		t.Fatal("bad swap suggestion")
	}
	parts, err := ResolveLayout(l, LayoutOpts{Disk: "/dev/sda", UEFI: true, DefaultFS: "ext4", DiskMiB: 200 * gib})
	if err != nil {
		t.Fatal(err)
	}
	if parts[1].FS != "swap" || parts[1].Type != "S" {
		t.Fatalf("%+v", parts[1])
	}
}

func TestESPMount(t *testing.T) {
	c := goodConfig()
	if c.ESPMount(true) != "/boot" || c.ESPMount(false) != "" {
		t.Fatal("wipe: new ESP on /boot")
	}
	c.Mode = ModeAlongside
	if c.ESPMount(true) != "/efi" {
		t.Fatal("alongside keeps the ESP on /efi")
	}
	c.Mode, c.FormatEFI = ModeManual, false
	if c.ESPMount(true) != "/efi" {
		t.Fatal("a kept ESP goes on /efi")
	}
	c.FormatEFI = true
	if c.ESPMount(true) != "/boot" {
		t.Fatal("a re-formatted ESP can be /boot")
	}
}

func TestValidateAlongside(t *testing.T) {
	c := goodConfig()
	c.Mode = ModeAlongside
	if c.Validate(true) == nil {
		t.Fatal("alongside needs an ESP and a layout")
	}
	c.EFIPart, c.Layout = "/dev/sda1", []PartSpec{{Mount: "/"}}
	if err := c.Validate(true); err != nil {
		t.Fatal(err)
	}
	if c.Validate(false) == nil {
		t.Fatal("alongside is UEFI only")
	}
}

func desktopAssets() fstest.MapFS {
	return fstest.MapFS{
		"packages/pacstrap.packages":                  {Data: []byte("base\n")},
		"packages/hyper.packages":                     {Data: []byte("hyprland waybar\n")},
		"packages/gui.packages":                       {Data: []byte("thunar\n")},
		"packages/greetd.packages":                    {Data: []byte("greetd greetd-tuigreet\n")},
		"packages/bluetooth.packages":                 {Data: []byte("bluez\n")},
		"packages/gpu-nvidia.packages":                {Data: []byte("nvidia-open-dkms nvidia-utils\n")},
		"packages/gpu-intel.packages":                 {Data: []byte("mesa vulkan-intel\n")},
		"packages/gpu-generic.packages":               {Data: []byte("mesa\n")},
		"packages/gpu-nvidia-hybrid.packages":         {Data: []byte("nvidia-prime\n")},
		"installation_folder/hyper/hypr/settings.lua": {Data: []byte("kb_layout = \"us\",\n")},
		"installation_folder/greetd/config.toml":      {Data: []byte("command = \"Hyprland --config @HOME@/.config/hypr/hyprland.lua\"\n")},
	}
}

func TestValidateDesktop(t *testing.T) {
	c := goodConfig()
	c.Desktop = "gnome"
	if c.Validate(true) == nil {
		t.Fatal("unknown desktop must be rejected")
	}
}

func logOf(t *testing.T, c Config, info sysinfo.Info, pick Picker) (string, []engine.Step) {
	t.Helper()
	env := engine.NewEnv(desktopAssets(), true, info)
	var log []string
	failed := engine.Run(context.Background(), env, Steps(c, info, "/tmp/x", realCatalog, pick), func(ev engine.Event) {
		if ev.Kind == engine.EvLog {
			log = append(log, ev.Line)
		}
	})
	return strings.Join(log, "\n"), failed
}

func TestExtrasHyprlandAndKDEHybridNvidia(t *testing.T) {
	c := goodConfig()
	c.Keymap, c.Kernels = "la-latin1", []string{"linux-zen"}
	c.Extras = []string{"desktop/hyprland", "desktop/kde", "codecs/codecs"}
	info := sysinfo.Info{UEFI: true, GPUs: []string{"intel", "nvidia"}, Bluetooth: true}
	all, failed := logOf(t, c, info, nil)
	if len(failed) != 0 {
		t.Fatalf("failed=%v\n%s", failed, all)
	}
	for _, w := range []string{
		"pacman -Syu --needed --noconfirm mesa vulkan-intel nvidia-open-dkms nvidia-utils nvidia-prime bluez linux-zen-headers",
		"write /mnt/etc/modprobe.d/nvidia.conf", "arch-chroot /mnt systemctl enable bluetooth.service",
		"pacman -Syu --needed --noconfirm plasma-meta konsole dolphin sddm",
		"kb_layout=latam", "chown -R pablo:pablo /home/pablo/.config",
		"write /mnt/usr/share/wayland-sessions/hyprland-dotfiles.desktop",
		"gst-libav", "arch-chroot /mnt systemctl enable sddm.service",
	} {
		if !strings.Contains(all, w) {
			t.Errorf("missing %q\n%s", w, all)
		}
	}
	if strings.Contains(all, "greetd") {
		t.Errorf("SDDM must win over greetd when KDE is selected:\n%s", all)
	}
	// the extras come after the user exists and before unmounting
	if u, k, end := strings.Index(all, "useradd"), strings.Index(all, "plasma-meta"), strings.LastIndex(all, "umount -R /mnt"); !(u < k && k < end) {
		t.Errorf("bad order:\n%s", all)
	}
}

func TestExtrasHyprlandAloneUsesGreetd(t *testing.T) {
	c := goodConfig()
	c.Extras = []string{"desktop/hyprland"}
	all, failed := logOf(t, c, sysinfo.Info{UEFI: true}, nil)
	if len(failed) != 0 {
		t.Fatalf("failed=%v\n%s", failed, all)
	}
	for _, w := range []string{"greetd greetd-tuigreet", "write /mnt/etc/greetd/config.toml", "systemctl enable greetd.service"} {
		if !strings.Contains(all, w) {
			t.Errorf("missing %q\n%s", w, all)
		}
	}
}

func TestExtrasConsoleAndLegacyDesktop(t *testing.T) {
	c := goodConfig()
	c.Desktop = DesktopHyprland // old config key: Hyprland without a login manager
	c.Defaults()
	if strings.Join(c.Extras, ",") != "desktop/hyprland,login/console" {
		t.Fatalf("%v", c.Extras)
	}
	all, _ := logOf(t, c, sysinfo.Info{UEFI: true}, nil)
	if strings.Contains(all, "greetd") || strings.Contains(all, "enable sddm") {
		t.Fatalf("console mode must not enable a login manager:\n%s", all)
	}
}

func TestExtrasNoneAndUnknown(t *testing.T) {
	all, failed := logOf(t, goodConfig(), sysinfo.Info{UEFI: true}, nil)
	if len(failed) != 0 || !strings.Contains(all, "no optional components selected") || strings.Contains(all, "hardware") {
		t.Fatalf("\n%s", all)
	}
	c := goodConfig()
	c.Extras = []string{"desktop/nope"}
	_, failed = logOf(t, c, sysinfo.Info{UEFI: true}, nil)
	if len(failed) != 1 || failed[0].ID != "extras" {
		t.Fatalf("unknown IDs must fail the extras step: %v", failed)
	}
}

// The picker is called only after the base system is installed, so the user
// can choose while pacstrap runs.
func TestPickerRunsAfterBase(t *testing.T) {
	var at string
	c := goodConfig()
	env := engine.NewEnv(desktopAssets(), true, sysinfo.Info{UEFI: true})
	var log []string
	pick := func(context.Context) ([]string, error) {
		at = strings.Join(log, "\n")
		return []string{"players/mpv"}, nil
	}
	engine.Run(context.Background(), env, Steps(c, sysinfo.Info{UEFI: true}, "/tmp/x", realCatalog, pick), func(ev engine.Event) {
		if ev.Kind == engine.EvLog {
			log = append(log, ev.Line)
		}
	})
	for _, w := range []string{"pacstrap", "grub-mkconfig", "useradd"} {
		if !strings.Contains(at, w) {
			t.Errorf("%q must run before the picker is consulted", w)
		}
	}
	if !strings.Contains(strings.Join(log, "\n"), "pacman -Syu --needed --noconfirm mpv") {
		t.Fatal("picked option was not installed")
	}
}

func TestKeyboardVariant(t *testing.T) {
	c := goodConfig()
	c.Keymap = "la-latin1"
	c.Defaults()
	if c.XKBLayout != "latam" || c.XKBVariant != "" {
		t.Fatalf("default from the console keymap: %q %q", c.XKBLayout, c.XKBVariant)
	}
	c.XKBVariant = "deadtilde"
	c.Extras = []string{"desktop/hyprland"}
	all, failed := logOf(t, c, sysinfo.Info{UEFI: true}, nil)
	if len(failed) != 0 {
		t.Fatalf("failed=%v\n%s", failed, all)
	}
	for _, w := range []string{"write /mnt/etc/X11/xorg.conf.d/00-keyboard.conf", "kb_layout=latam kb_variant=deadtilde"} {
		if !strings.Contains(all, w) {
			t.Errorf("missing %q\n%s", w, all)
		}
	}
	if !strings.Contains(X11Keyboard("latam", "deadtilde"), `Option "XkbVariant" "deadtilde"`) || strings.Contains(X11Keyboard("us", ""), "XkbVariant") {
		t.Fatal("bad 00-keyboard.conf")
	}
	c.XKBVariant = "dead tilde; rm"
	if c.Validate(true) == nil {
		t.Fatal("variants must be validated")
	}
}
