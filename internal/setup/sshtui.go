package setup

import (
	"context"
	"io/fs"

	"github.com/STR4NG3R/my-setup-arch/internal/engine"
	"github.com/STR4NG3R/my-setup-arch/internal/extras"
)

// SSHTUIScript is the sshtui installer bundled in the assets.
const SSHTUIScript = "installation_folder/scripts/install-sshtui.sh"

// SSHTUIHook installs the latest sshtui release with the bundled script, as
// root, into /usr/local/bin. root is "" for the running system or the mount
// point of a new system (the script then runs through arch-chroot).
func SSHTUIHook(root string) extras.Hook {
	return func(ctx context.Context, e *engine.Env, _ extras.Option) error {
		script, err := fs.ReadFile(e.Assets, SSHTUIScript)
		if err != nil {
			return err
		}
		args := []string{"env", "SSHTUI_INSTALL_DIR=/usr/local/bin", "sh", "-s"}
		o := engine.Opts{Stdin: string(script)}
		if root == "" {
			return e.SudoOpts(ctx, o, args...)
		}
		return e.Exec(ctx, o, "arch-chroot", append([]string{root}, args...)...)
	}
}
