#!/bin/sh
# Installs the latest sshtui release (https://github.com/STR4NG3R/sshtui).
# Copy of sshtui's install.sh, used by the "Tools: sshtui" option of arch-setup.
#
#   curl -fsSL https://raw.githubusercontent.com/STR4NG3R/sshtui/main/install.sh | sh
#
# Environment variables:
#   SSHTUI_VERSION      version to install, e.g. 0.1.0 (default: latest release)
#   SSHTUI_INSTALL_DIR  target directory (default: /usr/local/bin, uses sudo if needed)
set -eu

REPO="STR4NG3R/sshtui"
DIR="${SSHTUI_INSTALL_DIR:-/usr/local/bin}"

say() { printf 'sshtui: %s\n' "$*"; }
die() { printf 'sshtui: error: %s\n' "$*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || die "'$1' is required"; }

need curl
need tar
need uname

case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) die "unsupported OS $(uname -s). On Windows download the .zip from https://github.com/$REPO/releases" ;;
esac
case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "unsupported architecture $(uname -m)" ;;
esac

version="${SSHTUI_VERSION:-}"
if [ -z "$version" ]; then
	# The "latest" URL redirects to .../tag/vX.Y.Z (no API token or rate limit).
	url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest") ||
		die "could not find the latest release"
	version="${url##*/v}"
	[ -n "$version" ] && [ "$version" != "$url" ] || die "could not find the latest release"
fi
version="${version#v}"

name="sshtui_${version}_${os}_${arch}"
base="https://github.com/$REPO/releases/download/v$version"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

say "downloading $name"
curl -fsSL -o "$tmp/$name.tar.gz" "$base/$name.tar.gz" || die "download failed: $base/$name.tar.gz"
curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt" || die "download failed: $base/checksums.txt"

expected=$(awk -v f="$name.tar.gz" '$2 == f { print $1 }' "$tmp/checksums.txt")
[ -n "$expected" ] || die "$name.tar.gz is not listed in checksums.txt"
if command -v sha256sum >/dev/null 2>&1; then
	actual=$(sha256sum "$tmp/$name.tar.gz" | awk '{ print $1 }')
elif command -v shasum >/dev/null 2>&1; then
	actual=$(shasum -a 256 "$tmp/$name.tar.gz" | awk '{ print $1 }')
else
	die "sha256sum or shasum is required to verify the download"
fi
[ "$expected" = "$actual" ] || die "checksum mismatch (expected $expected, got $actual)"
say "checksum OK"

tar -xzf "$tmp/$name.tar.gz" -C "$tmp"
bin="$tmp/$name/sshtui"
[ -f "$bin" ] || die "archive does not contain sshtui"

sudo=""
if [ ! -d "$DIR" ] || [ ! -w "$DIR" ]; then
	if mkdir -p "$DIR" 2>/dev/null && [ -w "$DIR" ]; then
		:
	elif command -v sudo >/dev/null 2>&1; then
		sudo="sudo"
		say "installing to $DIR needs administrator rights (sudo)"
	else
		die "cannot write to $DIR; set SSHTUI_INSTALL_DIR to a writable directory"
	fi
fi
$sudo mkdir -p "$DIR"
$sudo install -m 755 "$bin" "$DIR/sshtui"

say "installed $("$DIR/sshtui" --version) to $DIR/sshtui"
case ":$PATH:" in
	*":$DIR:"*) ;;
	*) say "note: $DIR is not in your PATH" ;;
esac
