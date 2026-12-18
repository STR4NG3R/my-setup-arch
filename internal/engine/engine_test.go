package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestTunePacmanConf(t *testing.T) {
	in := "#Color\n#ParallelDownloads = 5\n\n#[multilib]\n#Include = /etc/pacman.d/mirrorlist\n\n#[custom]\n#Include = /x\n"
	got := TunePacmanConf(in)
	for _, want := range []string{"\nColor\n", "\nParallelDownloads = 5\n", "\n[multilib]\nInclude = /etc/pacman.d/mirrorlist\n", "#[custom]\n#Include = /x"} {
		if !strings.Contains("\n"+got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if TunePacmanConf(got) != got {
		t.Error("not idempotent")
	}
}

func TestCopyTreeBackupAndExec(t *testing.T) {
	home := t.TempDir()
	dst := filepath.Join(home, ".config")
	assets := fstest.MapFS{
		"cfg/a.conf":        {Data: []byte("new")},
		"cfg/sub/run.sh":    {Data: []byte("#!/bin/sh\necho hi\n")},
		"cfg/same/keep.txt": {Data: []byte("x")},
	}
	os.MkdirAll(filepath.Join(dst, "same"), 0o755)
	os.WriteFile(filepath.Join(dst, "a.conf"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(dst, "same", "keep.txt"), []byte("x"), 0o644)

	e := NewEnv(assets, false, Env{}.Info)
	e.Home = home
	if err := e.CopyTree("cfg", dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "a.conf")); string(b) != "new" {
		t.Fatalf("a.conf = %q", b)
	}
	bak, _ := filepath.Glob(filepath.Join(home, ".config-backup", "*", ".config", "a.conf"))
	if len(bak) != 1 {
		t.Fatalf("expected 1 backup, got %v", bak)
	}
	if b, _ := os.ReadFile(bak[0]); string(b) != "old" {
		t.Fatalf("backup = %q", b)
	}
	st, err := os.Stat(filepath.Join(dst, "sub", "run.sh"))
	if err != nil || st.Mode()&0o111 == 0 {
		t.Fatalf("run.sh not executable: %v %v", st, err)
	}
}

func TestRunAbortsOnCritical(t *testing.T) {
	e := NewEnv(fstest.MapFS{}, true, Env{}.Info)
	var ran []string
	mk := func(id string, crit bool, fail bool) Step {
		return Step{ID: id, Critical: crit, Run: func(context.Context, *Env) error {
			ran = append(ran, id)
			if fail {
				return os.ErrInvalid
			}
			return nil
		}}
	}
	steps := []Step{mk("a", false, true), mk("b", true, true), mk("c", false, false)}
	failed := Run(context.Background(), e, steps, func(Event) {})
	if len(failed) != 2 || failed[1].ID != "b" || strings.Join(ran, "") != "ab" {
		t.Fatalf("failed=%v ran=%v", failed, ran)
	}
}

func TestRunExpand(t *testing.T) {
	e := NewEnv(fstest.MapFS{}, true, Env{}.Info)
	var ran []string
	mk := func(id string) Step {
		return Step{ID: id, Title: id, Run: func(context.Context, *Env) error { ran = append(ran, id); return nil }}
	}
	steps := []Step{mk("a"), {ID: "x", Expand: func(context.Context, *Env) ([]Step, error) {
		return []Step{mk("x1"), mk("x2")}, nil
	}}, mk("z")}
	var titles []string
	starts := map[int]bool{}
	Run(context.Background(), e, steps, func(ev Event) {
		switch ev.Kind {
		case EvExpand:
			for _, s := range ev.Steps {
				titles = append(titles, s.ID)
			}
		case EvStart:
			starts[ev.Index] = true
		}
	})
	if strings.Join(ran, ",") != "a,x1,x2,z" || strings.Join(titles, ",") != "x1,x2" {
		t.Fatalf("ran=%v expanded=%v", ran, titles)
	}
	if len(starts) != 5 || !starts[4] {
		t.Fatalf("indexes must include the inserted steps: %v", starts)
	}
}
