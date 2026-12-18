package cachyos

import "testing"

func TestRepoEnabled(t *testing.T) {
	on := "[options]\n\n[cachyos-v3]\nInclude = /x\n\n[core]\n"
	off := "[options]\n\n#[cachyos]\n#Include = /x\n\n[core]\n[extra]\n"
	if !RepoEnabled(on) || RepoEnabled(off) {
		t.Fatal("bad detection")
	}
}

func TestIsKernel(t *testing.T) {
	if !IsKernel("linux-cachyos") || !IsKernel("linux-cachyos-lts") || IsKernel("linux-lts") || IsKernel("linux") {
		t.Fatal("bad kernel detection")
	}
}
