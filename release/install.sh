#!/bin/sh
# Installs the latest specpin into /usr/local/bin, or into $SPECPIN_INSTALL_DIR.
set -eu

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$os" in
  darwin|linux) ;;
  *) echo "This script is for macOS and Linux. On Windows, use install.ps1." >&2; exit 1 ;;
esac
arch=$(uname -m)
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) echo "specpin isn't built for $arch yet." >&2; exit 1 ;;
esac

base="${SPECPIN_RELEASES_URL:-https://github.com/specpinAI/specpin-releases/releases/latest/download}"
file="specpin_${os}_${arch}.tar.gz"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL "$base/$file" -o "$tmp/$file"
curl -fsSL "$base/checksums.txt" -o "$tmp/checksums.txt"

want=$(awk -v file="$file" '$2 == file { print $1 }' "$tmp/checksums.txt")
if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$tmp/$file" | cut -d ' ' -f 1)
else
  got=$(shasum -a 256 "$tmp/$file" | cut -d ' ' -f 1)
fi
if [ -z "$want" ] || [ "$want" != "$got" ]; then
  echo "The download of $file doesn't match its checksum. Nothing was installed." >&2
  exit 1
fi

tar -xzf "$tmp/$file" -C "$tmp" specpin
dir="${SPECPIN_INSTALL_DIR:-/usr/local/bin}"
sudo=""
if ! mkdir -p "$dir" 2>/dev/null || [ ! -w "$dir" ]; then
  echo "Installing into $dir needs your password."
  sudo=sudo
  sudo mkdir -p "$dir"
fi
$sudo mv "$tmp/specpin" "$dir/specpin"
echo "Installed $("$dir/specpin" version) in $dir"
case ":$PATH:" in
  *":$dir:"*) ;;
  *) echo "$dir isn't on your PATH yet, so add it before you run specpin." ;;
esac
