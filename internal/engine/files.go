package engine

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// TunePacmanConf enables Color, ParallelDownloads and the multilib repo.
// It is idempotent.
func TunePacmanConf(in string) string {
	lines := strings.Split(in, "\n")
	multilib := false
	for i, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case t == "#Color":
			lines[i] = "Color"
		case t == "#ParallelDownloads = 5":
			lines[i] = "ParallelDownloads = 5"
		case t == "#[multilib]":
			lines[i] = "[multilib]"
			multilib = true
		case multilib && strings.HasPrefix(t, "#Include"):
			lines[i] = strings.TrimPrefix(t, "#")
			multilib = false
		case t != "" && !strings.HasPrefix(t, "#"):
			multilib = false
		}
	}
	return strings.Join(lines, "\n")
}

// WriteFile writes content to path, creating parents and keeping a
// timestamped backup of any different existing file. It escalates with sudo
// when the process is not root.
func (e *Env) WriteFile(ctx context.Context, p, content string, mode os.FileMode) error {
	e.Logf("write %s (%o)", p, mode)
	if e.DryRun {
		return nil
	}
	if old, err := os.ReadFile(p); err == nil {
		if string(old) == content {
			return nil
		}
		bak := p + ".bak." + e.stamp
		if err := e.Sudo(ctx, "cp", "-a", p, bak); err != nil {
			return err
		}
	}
	if e.isRoot {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			return err
		}
		return os.Chmod(p, mode)
	}
	return e.SudoOpts(ctx, Opts{Stdin: content}, "install", "-Dm"+fmt.Sprintf("%o", mode), "/dev/stdin", p)
}

// BackupDir returns the per-run directory where overwritten user files go.
func (e *Env) BackupDir() string {
	if e.backupDir == "" {
		e.backupDir = filepath.Join(e.Home, ".config-backup", e.stamp)
	}
	return e.backupDir
}

// CopyTree copies the directory root of Assets into dst. Existing files whose
// content differs are first saved under BackupDir. Files starting with a
// shebang are made executable (embed.FS does not keep the exec bit).
func (e *Env) CopyTree(root, dst string) error {
	var copied, same int
	err := fs.WalkDir(e.Assets, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, root), "/")
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if d.IsDir() {
			if e.DryRun {
				return nil
			}
			return os.MkdirAll(target, 0o755)
		}
		data, err := fs.ReadFile(e.Assets, p)
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if bytes.HasPrefix(data, []byte("#!")) {
			mode = 0o755
		}
		if old, err := os.ReadFile(target); err == nil {
			if bytes.Equal(old, data) {
				same++
				return nil
			}
			if !e.DryRun {
				if err := e.backup(target); err != nil {
					return err
				}
			}
		}
		copied++
		if e.DryRun {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, mode); err != nil {
			return err
		}
		return os.Chmod(target, mode)
	})
	e.Logf("%s -> %s: %d copied, %d unchanged", path.Clean(root), dst, copied, same)
	return err
}

func (e *Env) backup(target string) error {
	rel, err := filepath.Rel(e.Home, target)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = strings.TrimPrefix(target, "/")
	}
	b := filepath.Join(e.BackupDir(), rel)
	if err := os.MkdirAll(filepath.Dir(b), 0o755); err != nil {
		return err
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return err
	}
	e.Logf("backup %s", b)
	return os.WriteFile(b, data, 0o600)
}
