// Package cachyos adds the CachyOS repositories (x86-64-v3/v4 optimized
// builds) and their kernels, on the running system or inside a new install
// mounted at /mnt.
package cachyos

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/STR4NG3R/my-setup-arch/internal/engine"
)

// TarballURL is the official repo-setup bundle (script + awk helpers).
const TarballURL = "https://mirror.cachyos.org/cachyos-repo.tar.xz"

// Kernels offered, with the package that provides each.
const (
	KernelDefault = "linux-cachyos"     // BORE scheduler, tuned for desktop
	KernelLTS     = "linux-cachyos-lts" // long-term support
)

// IsKernel reports whether name is a CachyOS kernel package.
func IsKernel(name string) bool { return strings.HasPrefix(name, "linux-cachyos") }

var repoRe = regexp.MustCompile(`(?m)^\[cachyos[a-z0-9-]*\]`)

// RepoEnabled reports whether a pacman.conf has an active CachyOS repo.
func RepoEnabled(conf string) bool { return repoRe.MatchString(conf) }

// inRoot runs a command on the host (root == "", through sudo) or inside the
// target system (arch-chroot).
func inRoot(ctx context.Context, e *engine.Env, root string, o engine.Opts, args ...string) error {
	if root == "" {
		return e.SudoOpts(ctx, o, args...)
	}
	return e.Exec(ctx, o, "arch-chroot", append([]string{root}, args...)...)
}

func confPath(root string) string { return filepath.Join(root, "etc", "pacman.conf") }

// InstallRepo runs the official cachyos-repo.sh. It installs the CachyOS
// keyring, mirrorlists and patched pacman, adds the repos matching the CPU
// and finishes with a full upgrade, which replaces the installed packages by
// their optimized builds. Prompts are answered with their defaults.
func InstallRepo(ctx context.Context, e *engine.Env, root string) error {
	if b, err := os.ReadFile(confPath(root)); err == nil && RepoEnabled(string(b)) {
		e.Log("CachyOS repos are already enabled")
		return nil
	}
	if e.DryRun {
		e.Logf("[dry-run] download %s and run cachyos-repo.sh --install (root=%q)", TarballURL, root)
		return nil
	}
	base := ""
	if root != "" {
		base = filepath.Join(root, "var", "tmp")
	}
	tmp, err := os.MkdirTemp(base, "cachyos-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	tarball := filepath.Join(tmp, "cachyos-repo.tar.xz")
	if err := download(ctx, TarballURL, tarball); err != nil {
		return err
	}
	if err := e.Run(ctx, "tar", "-xf", tarball, "-C", tmp); err != nil {
		return err
	}
	dir := filepath.Join(tmp, "cachyos-repo")
	if root != "" {
		dir = strings.TrimPrefix(dir, root) // path as seen from inside the chroot
	}
	// Blank lines accept every pacman default: yes to proceed, no to removals.
	o := engine.Opts{Stdin: strings.Repeat("\n", 300)}
	if err := inRoot(ctx, e, root, o, "sh", "-c", "cd '"+dir+"' && ./cachyos-repo.sh --install"); err != nil {
		return err
	}
	if b, err := os.ReadFile(confPath(root)); err != nil || !RepoEnabled(string(b)) {
		return fmt.Errorf("cachyos-repo.sh finished but no CachyOS repo is enabled in %s", confPath(root))
	}
	return nil
}

// InstallKernel installs a CachyOS kernel and its headers. The previous
// kernel stays installed as a fallback. When regen is true and GRUB manages
// /boot, its menu is regenerated.
func InstallKernel(ctx context.Context, e *engine.Env, root, kernel string, regen bool) error {
	if b, err := os.ReadFile(confPath(root)); !e.DryRun && (err != nil || !RepoEnabled(string(b))) {
		e.Log("the CachyOS repo is not enabled: skipping " + kernel)
		return nil
	}
	if err := inRoot(ctx, e, root, engine.Opts{}, "pacman", "-S", "--needed", "--noconfirm", kernel, kernel+"-headers"); err != nil {
		return err
	}
	if !regen {
		return nil
	}
	grubCfg := filepath.Join(root, "boot", "grub", "grub.cfg")
	if _, err := os.Stat(grubCfg); err != nil && !e.DryRun {
		e.Log("GRUB config not found: update your bootloader entries for " + kernel + " manually")
		return nil
	}
	return inRoot(ctx, e, root, engine.Opts{}, "grub-mkconfig", "-o", "/boot/grub/grub.cfg")
}

func download(ctx context.Context, url, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, resp.Status)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, resp.Body)
	return err
}
