#!/usr/bin/env bash
set -euo pipefail
# The headers and libraries are copied by root, then used by an unprivileged build.
umask 022

version=v0.26.0
case "$(uname -s)" in
  Darwin) platform=mac ;;
  Linux) platform=lnx ;;
  *) echo "unsupported Kiwi build platform: $(uname -s)" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  arm64|aarch64)
    if [[ "$(uname -s)" == Linux ]]; then
      architecture=aarch64
    else
      architecture=arm64
    fi
    ;;
  x86_64|amd64) architecture=x86_64 ;;
  *) echo "unsupported Kiwi architecture: $(uname -m)" >&2; exit 1 ;;
esac

archive="kiwi_${platform}_${architecture}_${version}.tgz"
url="https://github.com/bab2min/Kiwi/releases/download/${version}/${archive}"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

curl --fail --location "$url" --output "$work/kiwi.tgz"
case "$archive" in
  kiwi_lnx_aarch64_v0.26.0.tgz) expected_sha256=ecf2d6eb5b69a4481f4a6f50eaf105c8f3b2b6acfa4e099fcb0881875582a3fa ;;
  kiwi_lnx_x86_64_v0.26.0.tgz) expected_sha256=d574c5ec556e9a3d9cb7bd2986ddcbc5583298a9fbc64e49341d8f288a132e57 ;;
  kiwi_mac_arm64_v0.26.0.tgz) expected_sha256=d03574b4cbadb65e60fa9937df2b276d5af71645e55c985d336ca40c5efb9d96 ;;
  kiwi_mac_x86_64_v0.26.0.tgz) expected_sha256=d75a099a228884ac691152d6e0f5e676d444794ba64629427df1afb43311de85 ;;
  *) echo "missing pinned Kiwi checksum for $archive" >&2; exit 1 ;;
esac
actual_sha256="$(shasum -a 256 "$work/kiwi.tgz" | awk '{print $1}')"
if [[ "$actual_sha256" != "$expected_sha256" ]]; then
  echo "Kiwi archive checksum mismatch for $archive" >&2
  exit 1
fi
tar -xzf "$work/kiwi.tgz" -C "$work"
sudo mkdir -p /usr/local/include /usr/local/lib
sudo cp -R "$work/include/kiwi" /usr/local/include/
sudo cp -P "$work"/lib/libkiwi* /usr/local/lib/
if [[ "$(uname -s)" == Linux ]]; then
  sudo ldconfig
fi
