//go:build ignore

// gen.go writes layouts.json.gz: for every XKB layout used by the named
// console keymaps (internal/keymap), its description, its variants (from
// xkeyboard-config's evdev.lst) and the key map of each one (from xkbcli).
// Run it with `go generate ./internal/kbdpreview` on a machine with
// libxkbcommon and xkeyboard-config.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"sort"

	"github.com/STR4NG3R/my-setup-arch/internal/kbdpreview"
	"github.com/STR4NG3R/my-setup-arch/internal/keymap"
)

func main() {
	lst, err := os.ReadFile(kbdpreview.EvdevList)
	if err != nil {
		fail("%v", err)
	}
	descs, variants := kbdpreview.ParseEvdevList(string(lst))

	data := kbdpreview.Data{Layouts: map[string]kbdpreview.LayoutInfo{}, Maps: map[string]*kbdpreview.LayoutMap{}}
	layouts := map[string]bool{}
	for _, code := range keymap.Codes() {
		l, _ := keymap.XKB(code)
		layouts[l] = true
	}
	names := make([]string, 0, len(layouts))
	for l := range layouts {
		names = append(names, l)
	}
	sort.Strings(names)

	skipped := 0
	for _, l := range names {
		info := kbdpreview.LayoutInfo{Desc: descs[l]}
		for _, v := range append([]kbdpreview.Variant{{Name: "", Desc: descs[l]}}, variants[l]...) {
			lm, err := kbdpreview.Compile(l, v.Name)
			if err == nil && kbdpreview.MainKeys(lm) < 40 {
				err = fmt.Errorf("only %d main keys", kbdpreview.MainKeys(lm))
			}
			if err != nil {
				// A few variants (non-latin "phonetic" ones, mostly) do not
				// compile on their own or barely touch the main block.
				fmt.Fprintf(os.Stderr, "skip %s: %v\n", kbdpreview.Key(l, v.Name), err)
				skipped++
				continue
			}
			info.Variants = append(info.Variants, v)
			data.Maps[kbdpreview.Key(l, v.Name)] = lm
		}
		if len(info.Variants) == 0 {
			fail("layout %s has no usable map", l)
		}
		data.Layouts[l] = info
	}

	raw, err := json.Marshal(data)
	if err != nil {
		fail("%v", err)
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	zw.Write(raw)
	zw.Close()
	if err := os.WriteFile("layouts.json.gz", buf.Bytes(), 0o644); err != nil {
		fail("%v", err)
	}
	fmt.Printf("layouts.json.gz: %d layouts, %d maps (%d skipped), %d KB (%d KB raw)\n",
		len(data.Layouts), len(data.Maps), skipped, buf.Len()/1024, len(raw)/1024)
}

func fail(f string, a ...any) {
	fmt.Fprintf(os.Stderr, f+"\n", a...)
	os.Exit(1)
}
