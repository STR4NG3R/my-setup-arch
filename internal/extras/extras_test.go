package extras

import (
	"context"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/STR4NG3R/my-setup-arch/internal/engine"
)

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"packages/hyper.packages":                   {Data: []byte("hyprland waybar\n")},
		"packages/extras/desktop/group.txt":         {Data: []byte("title: Desktops\norder: 10\n")},
		"packages/extras/desktop/hyprland.packages": {Data: []byte("# title: Hyprland\n# lists: hyper\n# hook: hyprland\n# dm: greetd.service\n# default: true\n")},
		"packages/extras/desktop/kde.packages":      {Data: []byte("# title: KDE\n# dm: sddm.service\nplasma-meta sddm\n")},
		"packages/extras/desktop/gnome.packages":    {Data: []byte("# title: GNOME\n# dm: gdm.service\ngnome gdm\n")},
		"packages/extras/login/group.txt":           {Data: []byte("title: Login\norder: 15\n")},
		"packages/extras/login/console.packages":    {Data: []byte("# title: Console\n# hook: nologin\n")},
		"packages/extras/ai/group.txt":              {Data: []byte("title: AI\norder: 20\n")},
		"packages/extras/ai/ollama.packages":        {Data: []byte("# title: Ollama\n# hook: ollama\n# service: ollama.service\n")},
		"packages/extras/players/group.txt":         {Data: []byte("title: Players\norder: 31\n")},
		"packages/extras/players/mpv.packages":      {Data: []byte("# title: mpv\nmpv\n")},
	}
}

func TestLoad(t *testing.T) {
	cat, err := Load(testFS())
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, g := range cat.Groups {
		order = append(order, g.ID)
	}
	if strings.Join(order, ",") != "desktop,login,ai,players" {
		t.Fatalf("group order %v", order)
	}
	h, ok := cat.Find("desktop/hyprland")
	if !ok || strings.Join(h.Packages, " ") != "hyprland waybar" || h.Hook != "hyprland" || !h.Default || h.DM != "greetd.service" {
		t.Fatalf("%+v", h)
	}
	if d := cat.Defaults(); len(d) != 1 || d[0] != "desktop/hyprland" {
		t.Fatalf("defaults %v", d)
	}
	if _, err := cat.Resolve([]string{"nope/x"}); err == nil {
		t.Fatal("unknown IDs must be rejected")
	}
}

func TestChooseDM(t *testing.T) {
	cat, _ := Load(testFS())
	pick := func(ids ...string) []Option { o, _ := cat.Resolve(ids); return o }
	cases := map[string][]Option{
		"greetd.service": pick("desktop/hyprland"),
		"sddm.service":   pick("desktop/hyprland", "desktop/kde"),
		"gdm.service":    pick("desktop/kde", "desktop/gnome"),
		"":               pick("desktop/kde", "login/console"),
	}
	for want, opts := range cases {
		if got := ChooseDM(opts); got != want {
			t.Errorf("%v: got %q want %q", opts, got, want)
		}
	}
	if ChooseDM(pick("players/mpv")) != "" {
		t.Error("no desktop, no login manager")
	}
}

func TestStepsChroot(t *testing.T) {
	cat, _ := Load(testFS())
	opts, _ := cat.Resolve([]string{"desktop/kde", "desktop/hyprland", "ai/ollama", "players/mpv"})
	var hooked []string
	tg := Target{Root: "/mnt", Hooks: map[string]Hook{
		"hyprland": func(_ context.Context, _ *engine.Env, o Option) error { hooked = append(hooked, o.ID); return nil },
		"ollama":   func(_ context.Context, _ *engine.Env, o Option) error { hooked = append(hooked, o.ID); return nil },
	}}
	prelude := engine.Step{ID: "gpu", Title: "GPU", Run: func(context.Context, *engine.Env) error { return nil }}
	steps := tg.Steps(opts, prelude)
	var ids []string
	for _, s := range steps {
		ids = append(ids, s.ID)
	}
	if strings.Join(ids, ",") != "gpu,extra:desktop/hyprland,extra:desktop/kde,extra:ai/ollama,extra:players/mpv,extra:dm" {
		t.Fatalf("%v", ids)
	}
	env := engine.NewEnv(testFS(), true, engine.Env{}.Info)
	var log []string
	failed := engine.Run(context.Background(), env, steps, func(ev engine.Event) {
		if ev.Kind == engine.EvLog {
			log = append(log, ev.Line)
		}
	})
	all := strings.Join(log, "\n")
	if len(failed) != 0 {
		t.Fatalf("failed %v\n%s", failed, all)
	}
	for _, w := range []string{
		"arch-chroot /mnt pacman -Syu --needed --noconfirm plasma-meta sddm",
		"arch-chroot /mnt systemctl enable ollama.service",
		"arch-chroot /mnt systemctl enable sddm.service",
	} {
		if !strings.Contains(all, w) {
			t.Errorf("missing %q\n%s", w, all)
		}
	}
	if strings.Contains(all, "greetd") {
		t.Error("KDE's SDDM must win over greetd")
	}
	if strings.Join(hooked, ",") != "desktop/hyprland,ai/ollama" {
		t.Fatalf("hooks %v", hooked)
	}
}

func TestSkipHooksAndNoPrelude(t *testing.T) {
	cat, _ := Load(testFS())
	opts, _ := cat.Resolve([]string{"desktop/hyprland", "players/mpv"})
	tg := Target{SkipHooks: map[string]bool{"hyprland": true}}
	steps := tg.Steps(opts)
	if len(steps) != 2 || steps[0].ID != "extra:players/mpv" || steps[1].ID != "extra:dm" {
		t.Fatalf("%v", steps)
	}
	mpvOnly, _ := cat.Resolve([]string{"players/mpv"})
	pre := engine.Step{ID: "gpu"}
	if got := tg.Steps(mpvOnly, pre); len(got) != 1 {
		t.Fatal("the prelude is only for desktops")
	}
}

func TestParseMeta(t *testing.T) {
	m := ParseMeta("# title: A: B\n#desc:x\nnot meta\n# two words: no\n")
	if m["title"] != "A: B" || m["desc"] != "x" || len(m) != 2 {
		t.Fatalf("%v", m)
	}
}

// The real catalog must load and every option must have a title and either
// packages or a hook.
func TestRealCatalog(t *testing.T) {
	cat, err := Load(os.DirFS("../.."))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, g := range cat.Groups {
		for _, o := range g.Options {
			n++
			if o.Title == "" || (len(o.Packages) == 0 && o.Hook == "") {
				t.Errorf("%s: incomplete %+v", o.ID, o)
			}
		}
	}
	if n < 20 {
		t.Fatalf("only %d options", n)
	}
}
