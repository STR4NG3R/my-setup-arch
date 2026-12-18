#!/bin/sh
# Downloads the latest arch-setup release, verifies its checksum and installs it.
#
#   curl -fsSL https://raw.githubusercontent.com/STR4NG3R/my-setup-arch/master/install.sh | sh
#
# Works on the Arch ISO (as root) and on an installed system (asks for sudo).
# Environment variables:
#   ARCH_SETUP_VERSION      release to install, e.g. v0.1.0 (default: latest)
#   ARCH_SETUP_INSTALL_DIR  target directory (default: /usr/local/bin)
set -eu

REPO="STR4NG3R/my-setup-arch"
DIR="${ARCH_SETUP_INSTALL_DIR:-/usr/local/bin}"

say() { printf 'arch-setup: %s\n' "$*"; }
die() { printf 'arch-setup: error: %s\n' "$*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || die "'$1' is required"; }

need curl
need sha256sum
need uname

[ "$(uname -s)" = Linux ] || die "arch-setup is for Arch Linux"
case "$(uname -m)" in
	x86_64 | amd64) ;;
	*) die "only x86_64 builds are published (this machine is $(uname -m))" ;;
esac

version="${ARCH_SETUP_VERSION:-}"
if [ -z "$version" ]; then
	# The "latest" URL redirects to .../tag/<version> (no API token or rate limit).
	url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest") ||
		die "could not find the latest release"
	version="${url##*/tag/}"
	[ -n "$version" ] && [ "$version" != "$url" ] || die "could not find the latest release"
fi
case "$version" in v*) ;; *) version="v$version" ;; esac

base="https://github.com/$REPO/releases/download/$version"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

say "downloading $version"
curl -fsSL -o "$tmp/arch-setup" "$base/arch-setup" || die "download failed: $base/arch-setup"
curl -fsSL -o "$tmp/arch-setup.sha256" "$base/arch-setup.sha256" || die "download failed: $base/arch-setup.sha256"
(cd "$tmp" && sha256sum -c --status arch-setup.sha256) || die "checksum mismatch, not installing"
say "checksum OK"

# Run a command as root when the target directory is not writable.
as_root() {
	if [ -w "$DIR" ] || { [ ! -e "$DIR" ] && mkdir -p "$DIR" 2>/dev/null; }; then
		"$@"
	elif [ "$(id -u)" -eq 0 ]; then
		"$@"
	elif command -v sudo >/dev/null 2>&1; then
		sudo "$@"
	else
		die "cannot write to $DIR; set ARCH_SETUP_INSTALL_DIR to a writable directory"
	fi
}

as_root mkdir -p "$DIR"
as_root install -m 755 "$tmp/arch-setup" "$DIR/arch-setup"
say "installed arch-setup $("$DIR/arch-setup" -version) to $DIR/arch-setup"

case ":$PATH:" in
	*":$DIR:"*) say "run it with: arch-setup   (from the ISO: install; on an installed system: setup)" ;;
	*) say "note: $DIR is not in your PATH; run it with: $DIR/arch-setup" ;;
esac
