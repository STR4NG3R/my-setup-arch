package keymap

import "testing"

func TestNamesAreUnique(t *testing.T) {
	seen := map[string]string{}
	for code, n := range names {
		if other, dup := seen[n]; dup {
			t.Errorf("%q and %q share the name %q", code, other, n)
		}
		seen[n] = code
	}
}

func TestName(t *testing.T) {
	if n, ok := Name("la-latin1"); !ok || n != "Spanish (Latin America)" {
		t.Fatalf("%q %v", n, ok)
	}
	if _, ok := Name("zz-unknown"); ok {
		t.Fatal("unknown keymap must not have a name")
	}
}
