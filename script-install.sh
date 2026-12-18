#!/usr/bin/env bash
# Bootstrap: builds arch-setup (a static Go binary) and runs it.
#   sudo ./script-install.sh install   # from the Arch ISO
#   ./script-install.sh                # on an installed system
set -euo pipefail
cd "$(dirname "$(readlink -f "$0")")"

if ! command -v go >/dev/null; then
  echo "==> Installing Go to build arch-setup..."
  if [[ $EUID -eq 0 ]]; then pacman -Sy --needed --noconfirm go make; else sudo pacman -S --needed --noconfirm go make; fi
fi
make build
exec ./bin/arch-setup "$@"
