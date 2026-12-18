// Package kbdpreview draws a reference keyboard for an XKB layout and maps
// what the user types to the physical key, so the installer can show what a
// layout looks like before choosing it.
//
// The layout maps come from `xkbcli compile-keymap`. The Arch ISO does not ship
// xkbcli nor the XKB data, so the maps of the named layouts are generated at
// build time (go generate, see gen.go) and embedded; xkbcli is only used at run
// time, when present, for layouts that are not embedded.
package kbdpreview

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

//go:generate go run gen.go

// KeyLevels are the characters of a key without and with Shift.
type KeyLevels struct {
	Base  string `json:"b"`
	Shift string `json:"s"`
}

// LayoutMap is a layout: physical key code (e.g. "AC10") to its characters.
type LayoutMap struct {
	Code    string               `json:"-"`
	Variant string               `json:"-"`
	ByCode  map[string]KeyLevels `json:"k"`
}

var (
	keyBlockRe = regexp.MustCompile(`(?s)key\s+<([A-Z0-9]+)>\s*\{(.*?)\};`)
	// The first [...] of a block is group 1: either right after "{" or after
	// "symbols[1]=" when the key declares a type.
	symbolsRe = regexp.MustCompile(`(?:^\s*|symbols\[\d+\]\s*=\s*)\[([^\]]*)\]`)
	unicodeRe = regexp.MustCompile(`^U([0-9A-Fa-f]{4,6})$`)

	rows = [][]string{
		{"TLDE", "AE01", "AE02", "AE03", "AE04", "AE05", "AE06", "AE07", "AE08", "AE09", "AE10", "AE11", "AE12"},
		{"AD01", "AD02", "AD03", "AD04", "AD05", "AD06", "AD07", "AD08", "AD09", "AD10", "AD11", "AD12"},
		{"AC01", "AC02", "AC03", "AC04", "AC05", "AC06", "AC07", "AC08", "AC09", "AC10", "AC11", "BKSL"},
		{"LSGT", "AB01", "AB02", "AB03", "AB04", "AB05", "AB06", "AB07", "AB08", "AB09", "AB10"},
	}
	offsets = []int{0, 3, 4, 1} // columns each row is shifted right, like a real keyboard

	// symMap covers punctuation names and the dead keys, which have no
	// Unicode code point in the keysym table.
	symMap = map[string]string{
		"grave": "`", "asciitilde": "~", "exclam": "!", "at": "@",
		"numbersign": "#", "dollar": "$", "percent": "%", "asciicircum": "^",
		"ampersand": "&", "asterisk": "*", "parenleft": "(", "parenright": ")",
		"minus": "-", "underscore": "_", "equal": "=", "plus": "+",
		"bracketleft": "[", "braceleft": "{", "bracketright": "]", "braceright": "}",
		"backslash": `\`, "bar": "|", "semicolon": ";", "colon": ":",
		"apostrophe": "'", "quotedbl": `"`, "comma": ",", "less": "<",
		"period": ".", "greater": ">", "slash": "/", "question": "?",
		"questiondown": "¿", "exclamdown": "¡", "ntilde": "ñ", "Ntilde": "Ñ",
		"degree": "°", "notsign": "¬", "space": " ",
		"guillemotleft": "«", "guillemotright": "»",
		"dead_acute": "´", "dead_grave": "`", "dead_diaeresis": "¨",
		"dead_circumflex": "^", "dead_tilde": "~", "dead_cedilla": "¸",
		"dead_abovering": "°", "dead_doubleacute": "˝", "dead_caron": "ˇ",
		"dead_breve": "˘", "dead_ogonek": "˛", "dead_abovedot": "˙", "dead_macron": "¯",
	}

	//go:embed keysyms.tsv
	keysymsTSV string
	keysyms    map[string]string
	keysymsOne sync.Once

	//go:embed layouts.json.gz
	layoutsGz []byte
	data      Data
	embedOnce sync.Once
)

// EvdevList lists the XKB layouts and variants (xkeyboard-config).
var EvdevList = "/usr/share/X11/xkb/rules/evdev.lst"

// Variant is an XKB variant of a layout ("" is the layout itself).
type Variant struct {
	Name string `json:"n"`
	Desc string `json:"d"`
}

// LayoutInfo describes a layout and its variants, the default one first.
type LayoutInfo struct {
	Desc     string    `json:"d"`
	Variants []Variant `json:"v"`
}

// Data is the embedded file.
type Data struct {
	Layouts map[string]LayoutInfo `json:"layouts"`
	Maps    map[string]*LayoutMap `json:"maps"`
}

var variantLineRe = regexp.MustCompile(`^\s+(\S+)\s+(\S+):\s+(.*)$`)
var layoutLineRe = regexp.MustCompile(`^\s+(\S+)\s+(.*)$`)

// ParseEvdevList reads evdev.lst: layout descriptions and variants per layout.
func ParseEvdevList(text string) (descs map[string]string, variants map[string][]Variant) {
	descs, variants = map[string]string{}, map[string][]Variant{}
	section := ""
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "!") {
			section = strings.TrimSpace(strings.TrimPrefix(l, "!"))
			continue
		}
		switch section {
		case "layout":
			if m := layoutLineRe.FindStringSubmatch(l); m != nil {
				descs[m[1]] = strings.TrimSpace(m[2])
			}
		case "variant":
			if m := variantLineRe.FindStringSubmatch(l); m != nil {
				variants[m[2]] = append(variants[m[2]], Variant{Name: m[1], Desc: strings.TrimSpace(m[3])})
			}
		}
	}
	return descs, variants
}

func loadEmbedded() {
	data = Data{Layouts: map[string]LayoutInfo{}, Maps: map[string]*LayoutMap{}}
	zr, err := gzip.NewReader(bytes.NewReader(layoutsGz))
	if err != nil {
		return
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return
	}
	_ = json.Unmarshal(raw, &data)
}

// Variants returns the variants of a layout, the default one ("") first:
// from the embedded data or, for other layouts, from xkeyboard-config when it
// is installed.
func Variants(layout string) []Variant {
	embedOnce.Do(loadEmbedded)
	if info, ok := data.Layouts[layout]; ok {
		return info.Variants
	}
	b, err := os.ReadFile(EvdevList)
	if err != nil {
		return nil
	}
	descs, vars := ParseEvdevList(string(b))
	if _, ok := descs[layout]; !ok {
		return nil
	}
	return append([]Variant{{Name: "", Desc: descs[layout]}}, vars[layout]...)
}

// Key identifies a layout and variant ("latam", "" or "us", "intl").
func Key(layout, variant string) string { return layout + ":" + variant }

func loadKeysyms() {
	keysyms = map[string]string{}
	for _, l := range strings.Split(keysymsTSV, "\n") {
		name, hex, ok := strings.Cut(l, "\t")
		if !ok {
			continue
		}
		if cp, err := strconv.ParseInt(strings.TrimSpace(hex), 16, 32); err == nil {
			keysyms[name] = string(rune(cp))
		}
	}
}

// resolveSym turns a keysym name into the character it types. Unknown names
// give "" (an empty key) instead of a misleading first letter.
func resolveSym(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "NoSymbol" || s == "VoidSymbol" {
		return ""
	}
	if v, ok := symMap[s]; ok {
		return v
	}
	if len([]rune(s)) == 1 {
		return s
	}
	if m := unicodeRe.FindStringSubmatch(s); m != nil {
		if cp, err := strconv.ParseInt(m[1], 16, 32); err == nil {
			return string(rune(cp))
		}
	}
	keysymsOne.Do(loadKeysyms)
	return keysyms[s]
}

// Parse reads the keys of an xkbcli compile-keymap output.
func Parse(xkb string) map[string]KeyLevels {
	byCode := map[string]KeyLevels{}
	for _, m := range keyBlockRe.FindAllStringSubmatch(xkb, -1) {
		sm := symbolsRe.FindStringSubmatch(m[2])
		if sm == nil {
			continue
		}
		parts := strings.Split(sm[1], ",")
		var kl KeyLevels
		if len(parts) > 0 {
			kl.Base = resolveSym(parts[0])
		}
		if len(parts) > 1 {
			kl.Shift = resolveSym(parts[1])
		}
		if kl.Base != "" || kl.Shift != "" {
			byCode[m[1]] = kl
		}
	}
	return byCode
}

// Compile runs xkbcli for a layout.
func Compile(layout, variant string) (*LayoutMap, error) {
	args := []string{"compile-keymap", "--layout", layout}
	if variant != "" {
		args = append(args, "--variant", variant)
	}
	out, err := exec.Command("xkbcli", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("xkbcli %s: %w", Key(layout, variant), err)
	}
	return &LayoutMap{Code: layout, Variant: variant, ByCode: Parse(string(out))}, nil
}

// MainKeys counts the keys of the main block (the ones Render draws) that
// type something.
func MainKeys(lm *LayoutMap) int {
	n := 0
	for _, row := range rows {
		for _, c := range row {
			if kl, ok := lm.ByCode[c]; ok && kl.Base != "" {
				n++
			}
		}
	}
	return n
}

// Engine loads layouts (embedded first, then xkbcli) and keeps the host
// layout, the one the keyboard really types with, for Translate.
type Engine struct {
	host  *LayoutMap
	mu    sync.Mutex
	cache map[string]*LayoutMap
}

// NewEngine builds an engine whose host layout is the given one.
func NewEngine(hostLayout, hostVariant string) (*Engine, error) {
	e := &Engine{cache: map[string]*LayoutMap{}}
	hm, err := e.Load(hostLayout, hostVariant)
	if err != nil {
		return nil, err
	}
	e.host = hm
	return e, nil
}

// Load returns a layout map.
func (e *Engine) Load(layout, variant string) (*LayoutMap, error) {
	key := Key(layout, variant)
	e.mu.Lock()
	defer e.mu.Unlock()
	if cached, ok := e.cache[key]; ok {
		return cached, nil
	}
	embedOnce.Do(loadEmbedded)
	lm, ok := data.Maps[key]
	if ok {
		lm = &LayoutMap{Code: layout, Variant: variant, ByCode: lm.ByCode}
	} else {
		var err error
		if lm, err = Compile(layout, variant); err != nil {
			return nil, err
		}
	}
	e.cache[key] = lm
	return lm, nil
}

// find returns the key typing s on m, scanning the rows in order so the
// result is stable (Base wins over Shift).
func find(m *LayoutMap, s string) (code string, shift bool) {
	for _, level := range []bool{false, true} {
		for _, row := range rows {
			for _, c := range row {
				kl, ok := m.ByCode[c]
				if !ok {
					continue
				}
				if (!level && kl.Base == s) || (level && kl.Shift == s) {
					return c, level
				}
			}
		}
	}
	return "", false
}

// Translate maps a rune typed with the host layout to the character the
// target layout gives on the same physical key, and that key's code.
func (e *Engine) Translate(r rune, target *LayoutMap) (out string, keycode string) {
	s := string(r)
	code, shift := find(e.host, s)
	if code == "" {
		return s, ""
	}
	tk, ok := target.ByCode[code]
	switch {
	case !ok:
		return s, code
	case shift && tk.Shift != "":
		return tk.Shift, code
	case !shift && tk.Base != "":
		return tk.Base, code
	}
	return s, code
}

// Locate finds the key of a rune that was typed with the target layout
// already active (on the Linux console after loadkeys).
func Locate(r rune, target *LayoutMap) string {
	code, _ := find(target, string(r))
	return code
}

var (
	keyStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#565f89")).Width(3)
	activeKey  = keyStyle.BorderForeground(lipgloss.Color("#7aa2f7")).Bold(true).Reverse(true)
	shiftStyle = lipgloss.NewStyle().Faint(true)
)

// disp makes a symbol exactly one column wide.
func disp(s string) string {
	if s == "" {
		return " "
	}
	switch w := runewidth.StringWidth(s); {
	case w == 0:
		return "◌" + s // combining mark (Hebrew points...): show it on a dotted circle
	case w > 1:
		return "?" // would break the grid
	}
	return s
}

// cell is the 3-column label of a key: base and, when it differs, shift.
func cell(kl KeyLevels, active bool) string {
	sh := kl.Shift
	if strings.EqualFold(sh, kl.Base) {
		sh = ""
	}
	if active {
		return disp(kl.Base) + " " + disp(sh) // the reversed key is already distinct
	}
	return disp(kl.Base) + " " + shiftStyle.Render(disp(sh))
}

// Render returns the reference keyboard for target as rows of keycaps, with
// activeCode highlighted.
func Render(target *LayoutMap, activeCode string) string {
	var lines []string
	for i, row := range rows {
		var caps []string
		for _, code := range row {
			kl, ok := target.ByCode[code]
			if !ok {
				continue
			}
			st := keyStyle
			if code == activeCode {
				st = activeKey
			}
			caps = append(caps, st.Render(cell(kl, code == activeCode)))
		}
		if len(caps) == 0 { // keep the height of an empty row
			lines = append(lines, "\n\n")
			continue
		}
		r := lipgloss.JoinHorizontal(lipgloss.Top, caps...)
		lines = append(lines, lipgloss.NewStyle().PaddingLeft(offsets[i]).Render(r))
	}
	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}
