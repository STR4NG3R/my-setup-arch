package setup

import (
	"os"

	"github.com/STR4NG3R/my-setup-arch/internal/extras"
	"reflect"

	"github.com/STR4NG3R/my-setup-arch/internal/sysinfo"
	"strings"
	"testing"

	"github.com/STR4NG3R/my-setup-arch/internal/keymap"
)

func TestPatchKbLayout(t *testing.T) {
	src := "input = {\n    kb_layout = \"us\",\n    follow_mouse = 1,\n}\n"
	got := PatchKbLayout(src, "latam", "")
	if !strings.Contains(got, `    kb_layout = "latam",`) || strings.Contains(got, `"us"`) {
		t.Fatal(got)
	}
	got = PatchKbLayout(got, "us", "intl")
	if !strings.Contains(got, "kb_layout = \"us\",\n    kb_variant = \"intl\",") {
		t.Fatal(got)
	}
	// idempotent, and the variant is dropped when switching to a plain layout
	again := PatchKbLayout(got, "us", "intl")
	if again != got {
		t.Fatalf("not idempotent:\n%s", again)
	}
	if strings.Contains(PatchKbLayout(got, "es", ""), "kb_variant") {
		t.Fatal("stale variant kept")
	}
}

func TestXKB(t *testing.T) {
	cases := map[string][2]string{"la-latin1": {"latam", ""}, "us": {"us", ""}, "es": {"es", ""}, "us-acentos": {"us", "intl"}, "fr-pc": {"fr", ""}, "weird": {"us", ""}}
	for k, want := range cases {
		if l, v := keymap.XKB(k); l != want[0] || v != want[1] {
			t.Errorf("%s -> %s/%s want %v", k, l, v, want)
		}
	}
}

func TestAILists(t *testing.T) {
	cases := []struct {
		gpus    []string
		lists   []string
		backend string
	}{
		{nil, []string{"ai"}, "CPU"},
		{[]string{"intel"}, []string{"ai", "ai-intel"}, "Vulkan"},
		{[]string{"amd"}, []string{"ai", "ai-amd"}, "Vulkan"},
		{[]string{"intel", "nvidia"}, []string{"ai", "ai-nvidia"}, "CUDA"}, // hybrid laptop
	}
	for _, c := range cases {
		l, b := AILists(sysinfo.Info{GPUs: c.gpus})
		if !reflect.DeepEqual(l, c.lists) || b != c.backend {
			t.Errorf("%v: got %v %s", c.gpus, l, b)
		}
	}
}

func TestExtraStepsAreOptIn(t *testing.T) {
	cat, err := extras.Load(os.DirFS("../.."))
	if err != nil {
		t.Fatal(err)
	}
	steps := Steps(sysinfo.Info{}, cat)
	ids := map[string]bool{}
	for _, s := range steps {
		ids[s.ID] = true
		if strings.HasPrefix(s.ID, "extra:") && s.Default {
			t.Errorf("%s must be off by default", s.ID)
		}
	}
	for _, want := range []string{"extra:ai/ollama", "extra:desktop/kde", "extra:players/mpv", "hyprland"} {
		if !ids[want] {
			t.Errorf("missing step %s", want)
		}
	}
	if ids["extra:desktop/hyprland"] || ids["extra:login/console"] {
		t.Error("install-only options must not appear in setup")
	}
}

func TestParseX11Keyboard(t *testing.T) {
	conf := "Section \"InputClass\"\n  Identifier \"system-keyboard\"\n  Option \"XkbLayout\" \"latam,us\"\n  Option \"XkbVariant\" \"deadtilde,\"\nEndSection\n"
	if l, v := ParseX11Keyboard(conf); l != "latam" || v != "deadtilde" {
		t.Fatalf("%q %q", l, v)
	}
	if l, v := ParseX11Keyboard("Option \"XkbLayout\" \"de\"\n"); l != "de" || v != "" {
		t.Fatalf("%q %q", l, v)
	}
}
