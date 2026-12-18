// Package engine holds what both installer phases share: command execution
// with streamed output, root-aware file writes, package installation and the
// step pipeline.
package engine

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"strings"
	"time"

	"github.com/STR4NG3R/my-setup-arch/internal/pkgfile"
	"github.com/STR4NG3R/my-setup-arch/internal/sysinfo"
)

// Env is the execution context handed to every step.
type Env struct {
	Assets fs.FS // embedded (or on-disk) packages/, config/, ...
	Home   string
	User   string
	DryRun bool
	Info   sysinfo.Info
	Log    func(string) // receives every output line

	isRoot    bool
	stamp     string
	repoSet   map[string]struct{}
	backupDir string
}

// NewEnv builds an Env for the current user.
func NewEnv(assets fs.FS, dryRun bool, info sysinfo.Info) *Env {
	e := &Env{
		Assets: assets,
		DryRun: dryRun,
		Info:   info,
		Log:    func(string) {},
		isRoot: os.Geteuid() == 0,
		stamp:  time.Now().Format("20060102-150405"),
	}
	if u, err := user.Current(); err == nil {
		e.User, e.Home = u.Username, u.HomeDir
	}
	return e
}

// IsRoot reports whether the process already runs as root.
func (e *Env) IsRoot() bool { return e.isRoot }

// Logf emits a formatted line.
func (e *Env) Logf(format string, a ...any) { e.Log(fmt.Sprintf(format, a...)) }

// Opts tweaks a single command execution.
type Opts struct {
	Dir   string
	Stdin string // never logged, so it is safe for passwords
}

var (
	ansiRe     = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)
	progressRe = regexp.MustCompile(`\[[#\-.]+\]\s+\d+%`)
)

func splitLines(data []byte, atEOF bool) (int, []byte, error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// Exec runs a command, streaming stdout+stderr to Log. In dry-run mode it
// only prints the command.
func (e *Env) Exec(ctx context.Context, o Opts, name string, args ...string) error {
	line := name + " " + strings.Join(args, " ")
	if e.DryRun {
		e.Log("[dry-run] " + line)
		return nil
	}
	e.Log("$ " + line)

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = o.Dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.Stdin = strings.NewReader(o.Stdin)

	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		sc.Split(splitLines)
		for sc.Scan() {
			t := strings.TrimRight(ansiRe.ReplaceAllString(sc.Text(), ""), " \t")
			if t == "" || progressRe.MatchString(t) {
				continue
			}
			e.Log(t)
		}
		io.Copy(io.Discard, pr)
	}()
	err := cmd.Run()
	pw.Close()
	<-done
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// Run is Exec without options.
func (e *Env) Run(ctx context.Context, name string, args ...string) error {
	return e.Exec(ctx, Opts{}, name, args...)
}

// Sudo runs a command as root (directly when already root, via "sudo -n"
// otherwise so a missing ticket fails instead of hanging).
func (e *Env) Sudo(ctx context.Context, args ...string) error {
	return e.SudoOpts(ctx, Opts{}, args...)
}

// SudoOpts is Sudo with options.
func (e *Env) SudoOpts(ctx context.Context, o Opts, args ...string) error {
	if e.isRoot {
		return e.Exec(ctx, o, args[0], args[1:]...)
	}
	return e.Exec(ctx, o, "sudo", append([]string{"-n"}, args...)...)
}

// Query runs a read-only command and returns stdout. It always executes,
// even in dry-run mode.
func (e *Env) Query(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

// InstallPackages installs the union of packages/<list>.packages. Packages
// found in the sync databases go through pacman, the rest through paru (AUR).
func (e *Env) InstallPackages(ctx context.Context, lists ...string) error {
	names, err := pkgfile.Load(e.Assets, lists...)
	if err != nil {
		return err
	}
	return e.InstallNames(ctx, names)
}

// InstallNames is InstallPackages for an explicit list of names.
func (e *Env) InstallNames(ctx context.Context, names []string) error {
	repo, aur := e.Partition(ctx, names)
	if len(repo) > 0 {
		e.Logf("pacman: %s", strings.Join(repo, " "))
		args := append([]string{"pacman", "-S", "--needed", "--noconfirm"}, repo...)
		if err := e.Sudo(ctx, args...); err != nil {
			return err
		}
	}
	if len(aur) > 0 {
		if _, err := exec.LookPath("paru"); err != nil && !e.DryRun {
			return fmt.Errorf("not in the official repos and paru is not installed: %s (enable the \"paru\" step or remove them from packages/)", strings.Join(aur, " "))
		}
		e.Logf("AUR (paru): %s", strings.Join(aur, " "))
		args := append([]string{"-S", "--needed", "--noconfirm"}, aur...)
		if err := e.Run(ctx, "paru", args...); err != nil {
			return err
		}
	}
	return nil
}

// Partition splits names into official-repo packages and AUR ones using the
// local sync databases. If the databases cannot be read, everything is
// treated as official.
func (e *Env) Partition(ctx context.Context, names []string) (repo, aur []string) {
	if e.repoSet == nil {
		e.repoSet = map[string]struct{}{}
		if out, err := e.Query(ctx, "pacman", "-Slq"); err == nil {
			for _, n := range strings.Fields(out) {
				e.repoSet[n] = struct{}{}
			}
		}
		// Package groups (gnome, xfce4, ...) come from the repos too.
		if out, err := e.Query(ctx, "pacman", "-Sg"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				if g, _, ok := strings.Cut(line, " "); ok {
					e.repoSet[g] = struct{}{}
				}
			}
		}
	}
	if len(e.repoSet) == 0 {
		return names, nil
	}
	for _, n := range names {
		if _, ok := e.repoSet[n]; ok {
			repo = append(repo, n)
		} else {
			aur = append(aur, n)
		}
	}
	return
}

// ResetRepoCache must be called after the sync databases change.
func (e *Env) ResetRepoCache() { e.repoSet = nil }
