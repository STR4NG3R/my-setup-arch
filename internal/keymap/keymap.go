package keymap

import (
	"sort"
	"strings"
)

// xkb maps console keymaps that differ from their XKB layout name.
var xkb = map[string][2]string{
	"la-latin1": {"latam", ""}, "us-acentos": {"us", "intl"}, "uk": {"gb", ""},
	"de-latin1": {"de", ""}, "de-latin1-nodeadkeys": {"de", "nodeadkeys"}, "sg": {"ch", ""}, "be-latin1": {"be", ""}, "cz-qwertz": {"cz", ""},
	"br-abnt2": {"br", ""}, "pt-latin1": {"pt", ""}, "it2": {"it", ""},
	"sv-latin1": {"se", ""}, "no-latin1": {"no", ""}, "dk-latin1": {"dk", ""},
	"fr-latin9": {"fr", ""}, "fr-latin1": {"fr", ""}, "cf": {"ca", "fr"},
	"tr_q-latin5": {"tr", ""}, "jp106": {"jp", ""}, "dvorak": {"us", "dvorak"},
	"colemak": {"us", "colemak"}, "es-cp850": {"es", ""}, "ru-cp1251": {"ru", ""},
}

// XKB converts a console keymap (as in /etc/vconsole.conf) to the XKB
// layout and variant Wayland compositors expect. Unknown names fall back to
// the part before the first "-" when it looks like a language code.
func XKB(keymap string) (layout, variant string) {
	if v, ok := xkb[keymap]; ok {
		return v[0], v[1]
	}
	base, _, _ := strings.Cut(keymap, "-")
	if len(base) == 2 {
		return base, ""
	}
	return "us", ""
}

// names gives console keymaps a name a person can recognise.
var names = map[string]string{
	"us": "English (US)", "uk": "English (UK)", "us-acentos": "English (US, international)",
	"dvorak": "English (Dvorak)", "colemak": "English (Colemak)",
	"la-latin1": "Spanish (Latin America)", "es": "Spanish (Spain)", "es-cp850": "Spanish (Spain, CP850)",
	"pt-latin1": "Portuguese (Portugal)", "br-abnt2": "Portuguese (Brazil)",
	"fr": "French", "fr-latin1": "French (Latin-1)", "fr-latin9": "French (Latin-9)", "cf": "French (Canada)",
	"be-latin1": "Belgian", "de": "German (basic)", "de-latin1": "German", "de-latin1-nodeadkeys": "German (no dead keys)",
	"sg": "German (Switzerland)", "it": "Italian", "it2": "Italian (alt)", "nl": "Dutch",
	"sv-latin1": "Swedish", "no-latin1": "Norwegian", "dk-latin1": "Danish", "fi": "Finnish",
	"pl": "Polish", "pl2": "Polish (alt)", "cz": "Czech", "cz-qwertz": "Czech (QWERTZ)", "hu": "Hungarian",
	"ro": "Romanian", "ru": "Russian", "ru-cp1251": "Russian (CP1251)", "ua": "Ukrainian",
	"tr_q-latin5": "Turkish (Q)", "gr": "Greek", "il": "Hebrew", "jp106": "Japanese",
}

// Name returns the friendly name of a console keymap, if it has one.
func Name(code string) (string, bool) {
	n, ok := names[code]
	return n, ok
}

// Codes returns the console keymaps that have a friendly name, sorted.
func Codes() []string {
	out := make([]string, 0, len(names))
	for c := range names {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}
