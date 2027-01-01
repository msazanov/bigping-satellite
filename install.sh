#!/bin/sh
# User-local, executable only. Enrollment is a separate interactive operation.
set -eu
umask 077
case $(uname -s) in Linux) os=linux;; Darwin) os=darwin;; *) echo "Unsupported OS" >&2; exit 1;; esac
case $(uname -m) in
 x86_64|amd64) arch=amd64;;
 arm64|aarch64) arch=arm64;;
 armv7l|armv7) arch=armv7;;
 i?86) arch=386;;
 *) echo "Unsupported architecture" >&2; exit 1;;
esac
case "$os-$arch" in darwin-386|darwin-armv7) exit 1;; esac
asset=satellite-$os-$arch
version=${VERSION:-latest}
root=https://github.com/msazanov/bigping-satellite/releases
case "$version" in
 latest) base=$root/latest/download;;
 v[0-9]*) case "$version" in *[!a-zA-Z0-9.-]*) exit 2;; esac; base=$root/download/$version;;
 *) exit 2;;
esac
dir=${BIN_DIR:-"$HOME/.local/bin"}
mkdir -p "$dir"
tmp=$(mktemp -d "$dir/.satellite.XXXXXXXX")
trap 'rm -f "$tmp/SHA256SUMS" "$tmp/$asset"; rmdir "$tmp"' EXIT
for f in SHA256SUMS "$asset"; do
 curl --proto '=https' --proto-redir '=https' -fLsS --retry 3 --connect-timeout 15 --max-time 600 "$base/$f" -o "$tmp/$f"
done
expect=$(awk -v name="$asset" '$2==name {print $1}' "$tmp/SHA256SUMS")
if command -v sha256sum >/dev/null; then digest=$(sha256sum "$tmp/$asset"); else digest=$(shasum -a 256 "$tmp/$asset"); fi
[ "$expect" = "${digest%% *}" ] && [ "${#expect}" = 64 ] || { echo 'SHA256 mismatch' >&2; exit 1; }
chmod 755 "$tmp/$asset"
"$tmp/$asset" version
[ ! -d "$dir/satellite" ] && [ ! -L "$dir/satellite" ] || exit 1
mv -f "$tmp/$asset" "$dir/satellite"
printf 'Installed %s/satellite\n' "$dir"
