// Command arch-setup installs Arch Linux from the live ISO (network, keyboard,
// locale, disks, users) and sets up the Hyprland desktop afterwards.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/mattn/go-isatty"

	archsetup "github.com/STR4NG3R/my-setup-arch"
	"github.com/STR4NG3R/my-setup-arch/internal/engine"
	"github.com/STR4NG3R/my-setup-arch/internal/extras"
	"github.com/STR4NG3R/my-setup-arch/internal/install"
	"github.com/STR4NG3R/my-setup-arch/internal/pkgfile"
	"github.com/STR4NG3R/my-setup-arch/internal/setup"
	"github.com/STR4NG3R/my-setup-arch/internal/sysinfo"
	"github.com/STR4NG3R/my-setup-arch/internal/ui"
)

var version = "dev"

const usage = `arch-setup %s

Usage:
  arch-setup [install|setup|list] [options]

  install   From the Arch ISO: keyboard, WiFi, time zone, language, disk, user.
  setup     On the installed system: drivers, Hyprland, dotfiles, zram, etc.
  list      Show the package lists and which packages would come from the AUR.
  (no subcommand: a menu asks; non-interactive runs use install on the live ISO, setup otherwise)

Options:
`

type opts struct {
	dryRun  bool
	yes     bool
	noTUI   bool
	repo    string
	config  string
	only    string
	notLive bool
}

func main() {
	args := os.Args[1:]
	cmd := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var o opts
	fl := flag.NewFlagSet("arch-setup", flag.ExitOnError)
	fl.BoolVar(&o.dryRun, "dry-run", false, "print what would be done without running anything")
	fl.BoolVar(&o.yes, "yes", false, "do not ask: run the default steps (or --only)")
	fl.BoolVar(&o.noTUI, "no-tui", false, "plain text output instead of the TUI")
	fl.StringVar(&o.repo, "repo", "", "use packages/ and config/ from this directory instead of the embedded copy")
	fl.StringVar(&o.config, "config", "", "install: JSON file with the answers (unattended install)")
	fl.StringVar(&o.only, "only", "", "setup: comma-separated step IDs")
	fl.BoolVar(&o.notLive, "force-not-live", false, "install: allow running outside the live ISO (DANGEROUS)")
	showVersion := fl.Bool("version", false, "print the version")
	fl.Usage = func() { fmt.Fprintf(os.Stderr, usage, version); fl.PrintDefaults() }
	_ = fl.Parse(args)
	if *showVersion || cmd == "version" {
		fmt.Println(version)
		return
	}

	assets := fs.FS(archsetup.Assets)
	if o.repo != "" {
		assets = os.DirFS(o.repo)
	}
	info := sysinfo.Detect()
	if cmd == "" {
		cmd = "setup"
		if info.Live {
			cmd = "install"
		}
		// Interactive run without a subcommand: let the user choose the mode.
		if interactive(o) && !o.yes {
			m, ok := ui.PickMode(info)
			if !ok {
				fmt.Fprintln(os.Stderr, "cancelled")
				os.Exit(1)
			}
			cmd = m
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch cmd {
	case "install":
		err = runInstall(ctx, o, assets, info)
	case "setup":
		err = runSetup(ctx, o, assets, info)
	case "list":
		err = runList(ctx, assets, info)
	case "help":
		fl.Usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand: %q\n", cmd)
		fl.Usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func interactive(o opts) bool {
	return !o.noTUI && isatty.IsTerminal(os.Stdout.Fd()) && isatty.IsTerminal(os.Stdin.Fd())
}

func openLog(name string) (*os.File, string) {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		if h, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(h, ".local", "state")
		}
	}
	dir = filepath.Join(dir, "arch-setup")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		dir = os.TempDir()
	}
	p := filepath.Join(dir, fmt.Sprintf("%s-%s.log", name, time.Now().Format("20060102-150405")))
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, p
	}
	return f, p
}

// execute runs steps with the TUI or plain output and reports failures.
func execute(ctx context.Context, o opts, env *engine.Env, name, title string, steps []engine.Step, doneMsg string, ch *ui.Chooser) error {
	logf, logPath := openLog(name)
	var logw io.Writer
	if logf != nil {
		defer logf.Close()
		logw = logf
	}
	var failed []engine.Step
	if interactive(o) {
		var err error
		failed, err = ui.Run(ctx, env, title, steps, logw, logPath, doneMsg, ch)
		if err != nil {
			return err
		}
	} else {
		failed = ui.RunPlain(ctx, env, steps, os.Stdout, logw)
	}
	fmt.Println("Log:", logPath)
	if len(failed) > 0 {
		names := make([]string, len(failed))
		for i, f := range failed {
			names[i] = f.Title
		}
		return fmt.Errorf("failed: %s", strings.Join(names, ", "))
	}
	if !interactive(o) {
		fmt.Println(doneMsg)
	}
	return nil
}

func runSetup(ctx context.Context, o opts, assets fs.FS, info sysinfo.Info) error {
	if os.Geteuid() == 0 && !o.dryRun {
		return errors.New("run setup as your normal user (it uses sudo internally; makepkg refuses to run as root)")
	}
	if !info.ArchLike && !o.dryRun {
		return errors.New("this system does not look like Arch or an Arch derivative")
	}
	if info.Live && !o.dryRun {
		return errors.New("you are on the live ISO: setup would configure the USB, not an installed system. Run \"arch-setup install\" and, after rebooting into the new system, \"arch-setup setup\"")
	}
	env := engine.NewEnv(assets, o.dryRun, info)
	cat, err := extras.Load(assets)
	if err != nil {
		return err
	}
	all := setup.Steps(info, cat)

	var steps []engine.Step
	switch {
	case o.only != "":
		byID := map[string]engine.Step{}
		for _, s := range all {
			byID[s.ID] = s
		}
		for _, id := range strings.Split(o.only, ",") {
			s, ok := byID[strings.TrimSpace(id)]
			if !ok {
				return fmt.Errorf("unknown step %q (run 'list' to see the IDs)", id)
			}
			steps = append(steps, s)
		}
	case o.yes || !interactive(o):
		for _, s := range all {
			if s.Default {
				steps = append(steps, s)
			}
		}
	default:
		var ok bool
		if steps, ok = ui.SelectSteps(env, all, info); !ok {
			return errors.New("cancelled")
		}
	}
	if len(steps) == 0 {
		return errors.New("no steps selected")
	}
	if !o.dryRun {
		if err := sudoSession(ctx); err != nil {
			return err
		}
	}
	return execute(ctx, o, env, "setup", "post-install", steps,
		"Done. Log out and back in (or reboot) to apply the shell, groups and drivers.", nil)
}

// sudoSession asks for the password once, before the TUI takes the terminal,
// and keeps the ticket alive while the steps run.
func sudoSession(ctx context.Context) error {
	cmd := exec.Command("sudo", "-v")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("sudo: %w", err)
	}
	go func() {
		t := time.NewTicker(45 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				exec.Command("sudo", "-n", "-v").Run()
			}
		}
	}()
	return nil
}

func runInstall(ctx context.Context, o opts, assets fs.FS, info sysinfo.Info) error {
	if !info.Live && !o.notLive && !o.dryRun {
		return errors.New("install erases disks and only runs from the Arch live ISO (/run/archiso not found). " +
			"Use --dry-run to see the plan, or --force-not-live at your own risk")
	}
	if os.Geteuid() != 0 && !o.dryRun {
		return errors.New("install needs root (you already are on the ISO)")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}

	var cfg install.Config
	if o.config != "" {
		if cfg, err = install.LoadConfig(o.config); err != nil {
			return err
		}
		cfg.Defaults()
	} else {
		if !interactive(o) {
			return errors.New("no interactive terminal: pass --config file.json")
		}
		var ok bool
		if cfg, ok, err = ui.RunWizard(ctx, info, install.Config{}); err != nil {
			return err
		} else if !ok {
			return errors.New("installation cancelled; nothing was modified")
		}
	}
	if err := cfg.Validate(info.UEFI); err != nil {
		return err
	}

	if cfg.CachyOS && !info.V3 {
		return errors.New("the CachyOS repos need a CPU with x86-64-v3 support")
	}

	cat, err := extras.Load(assets)
	if err != nil {
		return err
	}
	if _, err := cat.Resolve(cfg.Extras); err != nil {
		return err
	}

	// Interactive installs pick the optional components on screen while the
	// base system installs; unattended ones take them from the config.
	var pick install.Picker
	var chooser *ui.Chooser
	if o.config == "" && interactive(o) {
		result := make(chan []string, 1)
		chooser = &ui.Chooser{Catalog: cat, Preselect: cat.Defaults(), Result: result}
		pick = func(ctx context.Context) ([]string, error) {
			select {
			case ids := <-result:
				return ids, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}

	env := engine.NewEnv(assets, o.dryRun, info)
	steps := install.Steps(cfg, info, self, cat, pick)
	if o.config != "" && !o.yes {
		fmt.Printf("Plan (disk %s, mode %s). Add --yes to run it or --dry-run to simulate it:\n", cfg.Disk, cfg.Mode)
		for i, s := range steps {
			fmt.Printf("  %2d. %s\n", i+1, s.Title)
		}
		return nil
	}
	return execute(ctx, o, env, "install", "Arch installation", steps,
		"Installation complete. Remove the USB and reboot. Run \"arch-setup\" as your user any time to add CLI tools, dotfiles and more optional components.", chooser)
}

func runList(ctx context.Context, assets fs.FS, info sysinfo.Info) error {
	fmt.Println("Setup steps:")
	for _, s := range setup.Steps(info, extras.Catalog{}) { // the optional components are listed below
		d := " "
		if s.Default {
			d = "*"
		}
		fmt.Printf("  %s %-12s %s\n", d, s.ID, s.Title)
	}
	fmt.Println("\n(* = enabled by default)")
	if cat, err := extras.Load(assets); err == nil {
		fmt.Println("\nOptional components (packages/extras; IDs for \"extras\" in --config):")
		for _, g := range cat.Groups {
			fmt.Printf("  %s\n", g.Title)
			for _, o := range g.Options {
				fmt.Printf("    %-22s %s\n", o.ID, o.Title)
			}
		}
	}
	fmt.Println("\nPackage lists:")
	fmt.Println("  (split computed from this machine's sync databases: third-party repos such as CachyOS can hide AUR packages;")
	fmt.Println("   'make check-packages' verifies the lists against archlinux.org)")
	env := engine.NewEnv(assets, true, info)
	ents, err := fs.ReadDir(assets, "packages")
	if err != nil {
		return err
	}
	var names []string
	for _, e := range ents {
		if n, ok := strings.CutSuffix(e.Name(), ".packages"); ok {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		pk, err := pkgfile.Load(assets, n)
		if err != nil {
			return err
		}
		repo, aur := env.Partition(ctx, pk)
		fmt.Printf("  %-18s %2d official", n, len(repo))
		if len(aur) > 0 {
			fmt.Printf(" · AUR: %s", strings.Join(aur, " "))
		}
		fmt.Println()
	}
	return nil
}
