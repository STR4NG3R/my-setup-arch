package kbdpreview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

// From real xkbcli output: a one-line key and a typed, multi-line one.
const sample = `
	key <AC10>               {	[          ntilde,          Ntilde,      asciitilde, dead_doubleacute ] };
	key <AE11>               {
		type= "FOUR_LEVEL_PLUS_LOCK",
		symbols[1]= [          ssharp,        question,       backslash,    questiondown,          SSHARP ]
	};
	key <AD01>               {
		type= "FOUR_LEVEL",
		symbols[1]= [   hebrew_qoph,               Q,           U05B8,        NoSymbol ]
	};
	key <AD11>               {	[      dead_acute,  dead_diaeresis,  dead_diaeresis,  dead_abovering ] };
	key <FK01>               {	[              F1 ] };
`

func TestParse(t *testing.T) {
	m := Parse(sample)
	want := map[string]KeyLevels{
		"AC10": {"ñ", "Ñ"},
		"AE11": {"ß", "?"}, // the old regex missed typed keys like this one
		"AD01": {"ק", "Q"},
		"AD11": {"´", "¨"},
	}
	for code, kl := range want {
		if m[code] != kl {
			t.Errorf("%s: got %+v want %+v", code, m[code], kl)
		}
	}
	if fk, ok := m["FK01"]; ok && fk.Base == "F" {
		t.Error("unknown keysym names must not turn into their first letter")
	}
}

func TestResolveSym(t *testing.T) {
	cases := map[string]string{"a": "a", "U05BE": "־", "Cyrillic_ya": "я", "NoSymbol": "", "dead_tilde": "~", "Shift_L": ""}
	for in, want := range cases {
		if got := resolveSym(in); got != want {
			t.Errorf("%s: %q want %q", in, got, want)
		}
	}
}

// The embedded maps must work without xkbcli (the Arch ISO has none).
func TestEmbeddedWithoutXkbcli(t *testing.T) {
	t.Setenv("PATH", "")
	e, err := NewEngine("us", "")
	if err != nil {
		t.Fatal(err)
	}
	latam, err := e.Load("latam", "")
	if err != nil {
		t.Fatal(err)
	}
	// The key right of L: ";" on us, "ñ" on latam.
	if out, code := e.Translate(';', latam); out != "ñ" || code != "AC10" {
		t.Fatalf("got %q %q", out, code)
	}
	if out, code := e.Translate(':', latam); out != "Ñ" || code != "AC10" {
		t.Fatalf("shift: got %q %q", out, code)
	}
	if out, code := e.Translate('€', latam); out != "€" || code != "" {
		t.Fatalf("unknown runes pass through: %q %q", out, code)
	}
	if Locate('ñ', latam) != "AC10" {
		t.Fatal("Locate must find ñ on latam")
	}
	if _, err := e.Load("xx-nope", ""); err == nil {
		t.Fatal("a layout that is neither embedded nor compilable must fail")
	}
}

// Every embedded layout renders 4 rows of 3-line keycaps, each row with lines
// of equal width, and fits the 80 columns of the Linux console.
func TestRenderAligned(t *testing.T) {
	e, err := NewEngine("us", "")
	if err != nil {
		t.Fatal(err)
	}
	embedOnce.Do(loadEmbedded)
	for key := range data.Maps {
		layout, variant, _ := strings.Cut(key, ":")
		lm, err := e.Load(layout, variant)
		if err != nil {
			t.Fatal(err)
		}
		out := Render(lm, "AC10")
		lines := strings.Split(out, "\n")
		if len(lines) != 12 {
			t.Fatalf("%s: %d lines", key, len(lines))
		}
		for r := 0; r < 4; r++ {
			w := lipgloss.Width(strings.TrimRight(lines[r*3], " "))
			for j := 1; j < 3; j++ {
				if got := lipgloss.Width(strings.TrimRight(lines[r*3+j], " ")); got != w {
					t.Errorf("%s row %d line %d: %d cols, want %d\n%s", key, r, j, got, w, out)
				}
			}
		}
		if w := lipgloss.Width(out); w > 80 {
			t.Errorf("%s: %d columns, does not fit the console", key, w)
		}
	}
}

func TestParseEvdevList(t *testing.T) {
	lst := "! model\n  pc105   Generic 105-key PC\n\n! layout\n  us   English (US)\n  latam  Spanish (Latin American)\n\n! variant\n  intl   us: English (US, intl., with dead keys)\n  deadtilde latam: Spanish (Latin American, dead tilde)\n\n! option\n  grp   Switching\n"
	descs, vars := ParseEvdevList(lst)
	if descs["latam"] != "Spanish (Latin American)" || len(descs) != 2 {
		t.Fatalf("%v", descs)
	}
	if v := vars["latam"]; len(v) != 1 || v[0].Name != "deadtilde" || v[0].Desc != "Spanish (Latin American, dead tilde)" {
		t.Fatalf("%v", vars)
	}
}

// Variants and their maps come from the embedded data, with no xkbcli and no
// xkeyboard-config (as on the Arch ISO).
func TestVariantsEmbedded(t *testing.T) {
	t.Setenv("PATH", "")
	old := EvdevList
	EvdevList = "/nonexistent"
	defer func() { EvdevList = old }()
	vs := Variants("latam")
	if len(vs) < 3 || vs[0].Name != "" {
		t.Fatalf("%v", vs)
	}
	names := map[string]bool{}
	for _, v := range vs {
		names[v.Name] = true
	}
	if !names["deadtilde"] {
		t.Fatalf("latam deadtilde missing: %v", vs)
	}
	e, err := NewEngine("us", "")
	if err != nil {
		t.Fatal(err)
	}
	dv, err := e.Load("us", "dvorak")
	if err != nil {
		t.Fatal(err)
	}
	// Dvorak: the "s" key of QWERTY types "o".
	if out, _ := e.Translate('s', dv); out != "o" {
		t.Fatalf("dvorak: %q", out)
	}
	if Variants("zz") != nil {
		t.Fatal("unknown layouts have no variants")
	}
}
