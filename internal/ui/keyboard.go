package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/STR4NG3R/my-setup-arch/internal/install"
	"github.com/STR4NG3R/my-setup-arch/internal/kbdpreview"
	"github.com/STR4NG3R/my-setup-arch/internal/keymap"
)

// keyboardPanel shows the reference keyboard of the highlighted layout and a
// box to try it. On the Linux console the layout is really loaded
// (loadkeys), so typed characters are shown as they come. Anywhere else (a
// terminal emulator, SSH) the keys are typed with the host layout and
// translated to the highlighted one.
type keyboardPanel struct {
	ctx      context.Context
	eng      *kbdpreview.Engine
	hostName string
	console  bool

	// resolve maps a list item to its XKB layout and variant; loadKeys says
	// whether items are console keymaps that can be loaded with loadkeys.
	resolve  func(item) (string, string)
	loadKeys bool

	// variants of the highlighted layout; vi is the one shown (←/→)
	layout   string
	variants []kbdpreview.Variant
	vi       int
	compact  bool // small terminal: no keyboard drawing
	// wantVariant preselects a variant the first time the panel shows a
	// layout that has it (when coming back to the screen).
	wantVariant string

	code   string // item highlighted
	target *kbdpreview.LayoutMap
	label  string
	live   bool // loadkeys succeeded for code
	text   []rune
	active string
	err    string
}

type kbLoadedMsg struct {
	code string
	ok   bool
}

// newKeyboardPanel previews console keymaps (and loads them on the console).
func newKeyboardPanel(ctx context.Context) *keyboardPanel {
	k := newPanel(ctx, "", "")
	k.loadKeys = true
	k.resolve = func(it item) (string, string) { return keymap.XKB(it.Value) }
	return k
}

func newPanel(ctx context.Context, hostL, hostV string) *keyboardPanel {
	k := &keyboardPanel{ctx: ctx, console: os.Getenv("TERM") == "linux"}
	layout, variant := hostL, hostV
	if layout == "" {
		layout, variant = hostLayout()
	}
	k.hostName = layout
	if variant != "" {
		k.hostName += " (" + variant + ")"
	}
	eng, err := kbdpreview.NewEngine(layout, variant)
	if err != nil {
		eng, _ = kbdpreview.NewEngine("us", "")
		k.hostName = "us"
	}
	k.eng = eng
	return k
}

// hostLayout guesses the XKB layout the keyboard types with right now:
// Hyprland's, then the system one (localectl), then us.
func hostLayout() (string, string) {
	first := func(s string) string { f, _, _ := strings.Cut(strings.TrimSpace(s), ","); return f }
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" {
		var l, v struct{ Str string }
		if out, err := exec.Command("hyprctl", "getoption", "input:kb_layout", "-j").Output(); err == nil && json.Unmarshal(out, &l) == nil && l.Str != "" {
			if out, err := exec.Command("hyprctl", "getoption", "input:kb_variant", "-j").Output(); err == nil {
				_ = json.Unmarshal(out, &v)
			}
			return first(l.Str), first(v.Str)
		}
	}
	if out, err := exec.Command("localectl", "status").Output(); err == nil {
		var layout, variant string
		for _, line := range strings.Split(string(out), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "X11 Layout:"); ok {
				layout = first(v)
			}
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "X11 Variant:"); ok {
				variant = first(v)
			}
		}
		if layout != "" {
			return layout, variant
		}
	}
	return "us", ""
}

func (k *keyboardPanel) Cursor(it item) tea.Cmd {
	k.code, k.active, k.text, k.live, k.err = it.Value, "", nil, false, ""
	layout, variant := k.resolve(it)
	k.layout, k.vi = layout, 0
	k.variants = kbdpreview.Variants(layout)
	want := variant
	if k.wantVariant != "" {
		want, k.wantVariant = k.wantVariant, ""
	}
	for i, v := range k.variants {
		if v.Name == want {
			k.vi = i
		}
	}
	k.loadTarget()
	if !k.loadKeys {
		return nil
	}
	code := it.Value
	return func() tea.Msg {
		// Only meaningful on the console; elsewhere it fails and the panel
		// translates from the host layout instead.
		return kbLoadedMsg{code: code, ok: k.console && install.LoadKeys(k.ctx, code) == nil}
	}
}

// Selection returns the XKB layout and variant shown.
func (k *keyboardPanel) Selection() (string, string) {
	if k.vi < len(k.variants) {
		return k.layout, k.variants[k.vi].Name
	}
	return k.layout, ""
}

// loadTarget loads the map of the layout and variant shown.
func (k *keyboardPanel) loadTarget() {
	layout, variant := k.Selection()
	k.label = layout
	if variant != "" {
		k.label += " (" + variant + ")"
	}
	k.target, k.err = nil, ""
	if lm, err := k.eng.Load(layout, variant); err == nil {
		k.target = lm
	} else {
		k.err = "no preview for " + k.label
	}
}

// Cycle shows the previous or next variant.
func (k *keyboardPanel) Cycle(dir int) {
	if n := len(k.variants); n > 1 {
		k.vi = (k.vi + dir + n) % n
		k.active, k.text = "", nil
		k.loadTarget()
	}
}

func (k *keyboardPanel) Msg(m tea.Msg) tea.Cmd {
	if l, ok := m.(kbLoadedMsg); ok && l.code == k.code {
		k.live = l.ok
	}
	return nil
}

func (k *keyboardPanel) variantLine() string {
	if len(k.variants) < 2 {
		return dimStyle.Render("Variant: none for this layout")
	}
	v := k.variants[k.vi]
	name := v.Desc
	if v.Name == "" {
		name += " (default)"
	}
	return "Variant: " + curStyle.Render("◀ "+name+" ▶") + dimStyle.Render(fmt.Sprintf("  %d/%d  (←/→)", k.vi+1, len(k.variants)))
}

func (k *keyboardPanel) Key(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyBackspace:
		if len(k.text) > 0 {
			k.text = k.text[:len(k.text)-1]
		}
		k.active = ""
	case tea.KeySpace:
		k.text = append(k.text, ' ')
	case tea.KeyRunes:
		for _, r := range msg.Runes {
			out, code := string(r), ""
			switch {
			case k.target == nil:
			case k.live:
				code = kbdpreview.Locate(r, k.target)
			default:
				out, code = k.eng.Translate(r, k.target)
			}
			k.text = append(k.text, []rune(out)...)
			k.active = code
		}
		if len(k.text) > 40 {
			k.text = k.text[len(k.text)-40:]
		}
	}
	return nil
}

// Typing makes Tab move the focus to the test box.
func (k *keyboardPanel) Typing() bool { return true }

// Height: variant line, title, 12 keyboard lines and the test box; on small
// consoles only the variant line and the test box.
func (k *keyboardPanel) Height(termH int) int {
	k.compact = termH < 38
	if k.compact {
		return 4
	}
	return 16
}

func (k *keyboardPanel) View(focused bool, width int) string {
	var b strings.Builder
	b.WriteString(k.variantLine() + "\n")
	if k.target == nil {
		msg := k.err
		if msg == "" {
			msg = "no preview"
		}
		return dimStyle.Render("Keyboard preview: " + msg)
	}
	mode := "simulated: you type with " + k.hostName + ", the box shows what " + k.label + " gives on the same keys"
	if k.live {
		mode = "live: the console is using this layout now"
	}
	if k.compact {
		b.WriteString(dimStyle.Render("(make the terminal taller to see the keyboard) "+mode) + "\n")
	} else {
		b.WriteString(titleStyle.Render("Keyboard: "+k.label) + "  " + dimStyle.Render(mode) + "\n")
		b.WriteString(kbdpreview.Render(k.target, k.active) + "\n")
	}
	box := "> " + string(k.text)
	if focused {
		box = curStyle.Render(box + "█")
	} else {
		box = dimStyle.Render(box + "  (Tab to type here)")
	}
	b.WriteString(box)
	return b.String()
}
