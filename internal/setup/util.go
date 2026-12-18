package setup

import (
	"io/fs"

	"github.com/STR4NG3R/my-setup-arch/internal/engine"
)

func fsReadFile(e *engine.Env, name string) (string, error) {
	b, err := fs.ReadFile(e.Assets, name)
	return string(b), err
}
