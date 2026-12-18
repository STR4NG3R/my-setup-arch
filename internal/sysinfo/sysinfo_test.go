package sysinfo

import "testing"

func TestArchLike(t *testing.T) {
	cases := map[string]bool{
		"ID=arch\n":                          true,
		"ID=cachyos\nID_LIKE=arch\n":         true,
		"ID=manjaro\nID_LIKE=\"arch\"\n":     true,
		"ID=ubuntu\nID_LIKE=debian\n":        false,
		"ID=archery\nID_LIKE=\"archlike\"\n": false,
	}
	for in, want := range cases {
		if got := ArchLike(in); got != want {
			t.Errorf("ArchLike(%q)=%v want %v", in, got, want)
		}
	}
}

func TestParseCPUInfo(t *testing.T) {
	in := "vendor_id\t: AuthenticAMD\nmodel name\t: Ryzen 7\nflags\t\t: avx avx2 bmi1 bmi2 f16c fma abm movbe xsave sse\n"
	v, m, f := ParseCPUInfo(in)
	if v != "amd" || m != "Ryzen 7" {
		t.Fatalf("got %q %q", v, m)
	}
	if !SupportsV3(f) || SupportsV4(f) {
		t.Fatal("expected v3 only")
	}
}

func TestGPUVendor(t *testing.T) {
	if GPUVendor("0x10DE") != "nvidia" || GPUVendor("0x8086") != "intel" || GPUVendor("0x1002") != "amd" || GPUVendor("0xabcd") != "" {
		t.Fatal("bad vendor mapping")
	}
}

func TestParseMemTotalMiB(t *testing.T) {
	if got := ParseMemTotalMiB("MemFree: 1 kB\nMemTotal:       16384000 kB\n"); got != 16000 {
		t.Fatal(got)
	}
	if ParseMemTotalMiB("nothing") != 0 {
		t.Fatal("bad input must give 0")
	}
}
