package pkgfile

import (
	"reflect"
	"testing"
	"testing/fstest"
)

func TestLoadDedupAndComments(t *testing.T) {
	fsys := fstest.MapFS{
		"packages/a.packages": {Data: []byte("# header\ngit curl # inline\n\nfish\n")},
		"packages/b.packages": {Data: []byte("curl\nneovim\n")},
	}
	got, err := Load(fsys, "a", "b")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"git", "curl", "fish", "neovim"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestLoadMissing(t *testing.T) {
	if _, err := Load(fstest.MapFS{}, "nope"); err == nil {
		t.Fatal("expected error")
	}
}
