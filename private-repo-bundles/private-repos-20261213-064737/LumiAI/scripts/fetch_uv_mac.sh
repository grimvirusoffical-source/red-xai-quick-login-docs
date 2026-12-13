#!/usr/bin/env bash
# Fetch the macOS uv binaries bundled into the Mac builds (desktop/vendor/mac/{arm64,x64}/uv).
# Pinned to one uv release and checked against its published sha256 before anything is installed.
set -euo pipefail
UV_VERSION="0.13.1"
UV_SHA256_AARCH64="cfe454573412ff7380d15fc7dae5997ab53ffce72fce0a78e91ddbc84001acd2"
UV_SHA256_X86_64="bb7b805bdcf3d0bc8c74ceb94569e6b3e8aa35bd492acdbb9d46bf46d9d4ff6b"
cd "$(dirname "$0")/../desktop/vendor/mac"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
for pair in "arm64:aarch64:$UV_SHA256_AARCH64" "x64:x86_64:$UV_SHA256_X86_64"; do
  IFS=: read -r dir triple sum <<<"$pair"
  mkdir -p "$dir"
  tgz="$tmp/uv-${triple}.tar.gz"
  curl -sSfL -o "$tgz" "https://github.com/astral-sh/uv/releases/download/${UV_VERSION}/uv-${triple}-apple-darwin.tar.gz"
  if command -v shasum >/dev/null; then
    echo "${sum}  ${tgz}" | shasum -a 256 -c -
  else
    echo "${sum}  ${tgz}" | sha256sum -c -
  fi
  tar xzf "$tgz" -C "$tmp"
  install -m 755 "$tmp/uv-${triple}-apple-darwin/uv" "$dir/uv"
done
