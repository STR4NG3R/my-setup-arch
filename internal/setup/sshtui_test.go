package setup

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/STR4NG3R/my-setup-arch/internal/engine"
	"github.com/STR4NG3R/my-setup-arch/internal/extras"
	"github.com/STR4NG3R/my-setup-arch/internal/sysinfo"
)

func TestSSHTUIOption(t *testing.T) {
	assets := os.DirFS("../..")
	cat, err := extras.Load(assets)
	if err != nil {
		t.Fatal(err)
	}
	var opt *extras.Option
	for _, g := range cat.Groups {
		for i := range g.Options {
			if g.Options[i].ID == "tools/sshtui" {
				opt = &g.Options[i]
			}
		}
	}
	if opt == nil || opt.Hook != "sshtui" {
		t.Fatalf("tools/sshtui option missing or without hook: %+v", opt)
	}
	if !HostTarget(sysinfo.Info{}).Usable(*opt) {
		t.Fatal("sshtui should be offered on an installed system")
	}

	for _, root := range []string{"", "/mnt"} {
		e := engine.NewEnv(assets, true, sysinfo.Info{})
		var mu sync.Mutex
		var logs []string
		e.Log = func(s string) { mu.Lock(); logs = append(logs, s); mu.Unlock() }
		if err := SSHTUIHook(root)(context.Background(), e, *opt); err != nil {
			t.Fatalf("root %q: %v", root, err)
		}
		all := strings.Join(logs, "\n")
		if !strings.Contains(all, "SSHTUI_INSTALL_DIR=/usr/local/bin sh -s") {
			t.Fatalf("root %q: unexpected command:\n%s", root, all)
		}
		if root != "" && !strings.Contains(all, "arch-chroot /mnt") {
			t.Fatalf("new system must use arch-chroot:\n%s", all)
		}
	}
}
