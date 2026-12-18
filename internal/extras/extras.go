// Package extras reads the catalog of optional components (desktops, AI,
// multimedia...) from packages/extras/<group>/<option>.packages and turns a
// selection into installer steps, for the running system or for a new system
// mounted at a chroot.
//
// Each option file holds package names plus metadata comments:
//
//	# title:   name shown in the menus
//	# desc:    one-line description
//	# lists:   other package lists to include (packages/<list>.packages)
//	# service: systemd unit to enable after installing
//	# dm:      display manager unit it brings (only one is enabled)
//	# hook:    extra action implemented in Go by the caller
//	# default: true to preselect it in the installer
//	# order:   position inside its group (lower first; default 100, then by name)
//
// Each group directory has a group.txt with "title:" and "order:".
package extras

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/STR4NG3R/my-setup-arch/internal/engine"
	"github.com/STR4NG3R/my-setup-arch/internal/pkgfile"
)

const root = "packages/extras"

// Option is one selectable component.
type Option struct {
	ID       string // "<group>/<name>"
	Group    string
	Title    string
	Desc     string
	Packages []string
	Service  string
	DM       string
	Hook     string
	Default  bool
	Order    int
}

// Group is a section of the menu.
type Group struct {
	ID, Title string
	Order     int
	Options   []Option
}

// Catalog is every group, in menu order.
type Catalog struct{ Groups []Group }

// ParseMeta reads the "# key: value" lines of an option or group file.
func ParseMeta(text string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "#"))
		if k, v, ok := strings.Cut(l, ":"); ok && !strings.ContainsAny(k, " \t") && k != "" {
			m[strings.ToLower(k)] = strings.TrimSpace(v)
		}
	}
	return m
}

// Load reads the catalog. Option packages include the lists named in "lists".
func Load(fsys fs.FS) (Catalog, error) {
	dirs, err := fs.ReadDir(fsys, root)
	if err != nil {
		return Catalog{}, fmt.Errorf("extras catalog: %w", err)
	}
	var cat Catalog
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		g := Group{ID: d.Name(), Title: d.Name(), Order: 1000}
		if b, err := fs.ReadFile(fsys, path.Join(root, d.Name(), "group.txt")); err == nil {
			m := ParseMeta(string(b))
			if m["title"] != "" {
				g.Title = m["title"]
			}
			if n, err := strconv.Atoi(m["order"]); err == nil {
				g.Order = n
			}
		}
		files, err := fs.ReadDir(fsys, path.Join(root, d.Name()))
		if err != nil {
			return Catalog{}, err
		}
		for _, f := range files {
			name, ok := strings.CutSuffix(f.Name(), ".packages")
			if !ok {
				continue
			}
			text, err := fs.ReadFile(fsys, path.Join(root, d.Name(), f.Name()))
			if err != nil {
				return Catalog{}, err
			}
			m := ParseMeta(string(text))
			o := Option{ID: d.Name() + "/" + name, Group: d.Name(), Title: m["title"], Desc: m["desc"],
				Service: m["service"], DM: m["dm"], Hook: m["hook"], Default: m["default"] == "true"}
			if o.Title == "" {
				o.Title = name
			}
			o.Order = 100
			if n, err := strconv.Atoi(m["order"]); err == nil {
				o.Order = n
			}
			if o.Packages, err = pkgfile.Parse(strings.NewReader(string(text))); err != nil {
				return Catalog{}, err
			}
			if lists := strings.Fields(m["lists"]); len(lists) > 0 {
				more, err := pkgfile.Load(fsys, lists...)
				if err != nil {
					return Catalog{}, fmt.Errorf("%s: %w", o.ID, err)
				}
				o.Packages = append(more, o.Packages...)
			}
			g.Options = append(g.Options, o)
		}
		sort.SliceStable(g.Options, func(i, j int) bool { return g.Options[i].Order < g.Options[j].Order })
		if len(g.Options) > 0 {
			cat.Groups = append(cat.Groups, g)
		}
	}
	sort.SliceStable(cat.Groups, func(i, j int) bool { return cat.Groups[i].Order < cat.Groups[j].Order })
	return cat, nil
}

// Find returns the option with the given ID.
func (c Catalog) Find(id string) (Option, bool) {
	for _, g := range c.Groups {
		for _, o := range g.Options {
			if o.ID == id {
				return o, true
			}
		}
	}
	return Option{}, false
}

// Resolve maps IDs to options, in catalog order, and rejects unknown IDs.
func (c Catalog) Resolve(ids []string) ([]Option, error) {
	want := map[string]bool{}
	for _, id := range ids {
		if _, ok := c.Find(id); !ok {
			return nil, fmt.Errorf("unknown optional component %q (see packages/extras)", id)
		}
		want[id] = true
	}
	var out []Option
	for _, g := range c.Groups {
		for _, o := range g.Options {
			if want[o.ID] {
				out = append(out, o)
			}
		}
	}
	return out, nil
}

// Defaults returns the IDs preselected in the installer.
func (c Catalog) Defaults() []string {
	var out []string
	for _, g := range c.Groups {
		for _, o := range g.Options {
			if o.Default {
				out = append(out, o.ID)
			}
		}
	}
	return out
}

// dmPriority decides which login manager wins when several desktops are
// chosen: the full desktops' own managers first, greetd (Hyprland) last.
var dmPriority = []string{"gdm.service", "sddm.service", "lightdm.service", "greetd.service"}

// ChooseDM returns the display manager to enable for a selection, or "" when
// none applies or the user asked for the console.
func ChooseDM(opts []Option) string {
	have := map[string]bool{}
	for _, o := range opts {
		if o.Hook == "nologin" {
			return ""
		}
		if o.DM != "" {
			have[o.DM] = true
		}
	}
	for _, dm := range dmPriority {
		if have[dm] {
			return dm
		}
	}
	return ""
}

// HasDesktop reports whether the selection includes a desktop environment.
func HasDesktop(opts []Option) bool {
	for _, o := range opts {
		if o.Group == "desktop" {
			return true
		}
	}
	return false
}

// Hook runs the Go side of an option after its packages are installed.
type Hook func(ctx context.Context, e *engine.Env, o Option) error

// Target says where the components are installed.
type Target struct {
	// Root is "" for the running system (through sudo) or the mount point of
	// a new system (through arch-chroot).
	Root  string
	Hooks map[string]Hook
	// BeforeDM runs right before the display manager is enabled (greetd needs
	// its config written first).
	BeforeDM func(ctx context.Context, e *engine.Env, dm string) error
	// SkipHooks lists hooks that make no sense here; options using them are
	// left out (for example the Hyprland dotfiles hook outside the installer).
	SkipHooks map[string]bool
}

func (t Target) run(ctx context.Context, e *engine.Env, args ...string) error {
	if t.Root == "" {
		return e.Sudo(ctx, args...)
	}
	return e.Run(ctx, "arch-chroot", append([]string{t.Root}, args...)...)
}

// Install installs package names on the target.
func (t Target) Install(ctx context.Context, e *engine.Env, names []string) error {
	if len(names) == 0 {
		return nil
	}
	if t.Root == "" {
		return e.InstallNames(ctx, names)
	}
	// -Syu, not -S: the new system enabled multilib in its pacman.conf and
	// that database is not synced yet. It is a no-op upgrade otherwise.
	return t.run(ctx, e, append([]string{"pacman", "-Syu", "--needed", "--noconfirm"}, names...)...)
}

// Enable enables (and on the running system starts) a service.
func (t Target) Enable(ctx context.Context, e *engine.Env, unit string) error {
	if t.Root == "" {
		return t.run(ctx, e, "systemctl", "enable", "--now", unit)
	}
	return t.run(ctx, e, "systemctl", "enable", unit)
}

// EnableDM enables a display manager. On the running system it never
// replaces one that is already set up; it only says how to switch.
func (t Target) EnableDM(ctx context.Context, e *engine.Env, dm string) error {
	if t.BeforeDM != nil {
		if err := t.BeforeDM(ctx, e, dm); err != nil {
			return err
		}
	}
	if t.Root == "" {
		if cur, err := os.Readlink("/etc/systemd/system/display-manager.service"); err == nil {
			if path.Base(cur) != dm {
				e.Logf("keeping the current login manager (%s). To switch: sudo systemctl enable --force %s", path.Base(cur), dm)
			}
			return nil
		}
		return t.run(ctx, e, "systemctl", "enable", dm) // takes effect at the next boot
	}
	return t.run(ctx, e, "systemctl", "enable", dm)
}

// OptionStep installs one option: packages, hook, then service.
func (t Target) OptionStep(o Option) engine.Step {
	return engine.Step{ID: "extra:" + o.ID, Title: "Install " + o.Title, Desc: o.Desc, Run: func(ctx context.Context, e *engine.Env) error {
		if err := t.Install(ctx, e, o.Packages); err != nil {
			return err
		}
		// The hook may install more packages (Ollama's GPU backend), so the
		// service is enabled after it.
		if o.Hook != "" && o.Hook != "nologin" {
			h, ok := t.Hooks[o.Hook]
			if !ok {
				return fmt.Errorf("%s: hook %q is not available here", o.ID, o.Hook)
			}
			if err := h(ctx, e, o); err != nil {
				return err
			}
		}
		if o.Service != "" {
			return t.Enable(ctx, e, o.Service)
		}
		return nil
	}}
}

// Usable reports whether an option can be installed on this target.
func (t Target) Usable(o Option) bool { return !t.SkipHooks[o.Hook] }

// Steps returns the steps for a selection: one per option, then the login
// manager. prelude steps (drivers...) go first when the selection has a desktop.
func (t Target) Steps(opts []Option, prelude ...engine.Step) []engine.Step {
	var steps []engine.Step
	if HasDesktop(opts) {
		steps = append(steps, prelude...)
	}
	for _, o := range opts {
		if t.Usable(o) {
			steps = append(steps, t.OptionStep(o))
		}
	}
	if dm := ChooseDM(opts); dm != "" {
		steps = append(steps, engine.Step{ID: "extra:dm", Title: "Enable the login screen (" + strings.TrimSuffix(dm, ".service") + ")",
			Run: func(ctx context.Context, e *engine.Env) error { return t.EnableDM(ctx, e, dm) }})
	}
	return steps
}

// ErrNoCatalog is returned when the assets have no packages/extras.
var ErrNoCatalog = errors.New("no optional components catalog")
