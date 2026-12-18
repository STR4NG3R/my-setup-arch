// Package archsetup embeds the repo assets (package lists, dotfiles) so the
// installer binary is self-contained and can run from a bare Arch ISO.
package archsetup

import "embed"

// Assets holds packages/, config/, installation_folder/ and .tmux.conf.
//
//go:embed all:packages all:config all:installation_folder .tmux.conf
var Assets embed.FS
