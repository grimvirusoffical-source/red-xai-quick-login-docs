#!/usr/bin/env bash
# Builds dist/: desktop apps (linux, macOS arm64/x64, Windows x64), CLI binaries, the four extension
# packages, and SHA256SUMS. Nothing is published.
# macOS: ad-hoc codesigned with rcodesign (hardened runtime, entitlements) as .zip, plus .rarxai
# packages signed with a Rotten Apple developer key (scripts/sign-mac-dist.sh). Developer ID signing
# and notarisation happen on a Mac afterwards (scripts/mac-sign-notarize.sh). Windows/Linux: unsigned.
set -euo pipefail
cd "$(dirname "$0")/.."
BN=$(scripts/build-number.sh)   # build number in every binary, app and package (commit count)
V=$(sed -n 's/^const Version = "\(.*\)"/\1/p' internal/engine/*.go | sed -n 1p)
rm -rf dist && mkdir -p dist
(cd desktop && node scripts/package.js linux-x64 darwin-arm64 darwin-x64 win32-x64)
# byte-reproducible desktop archives: sorted entries, every mtime = the commit time (QA L2)
export SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct 2>/dev/null || echo 315532800)}
python3 scripts/repro-archive.py tgz "dist/QuickLaunch-$V-linux-x64.tar.gz" desktop/out/QuickLaunch-linux-x64
python3 scripts/repro-archive.py zip "dist/QuickLaunch-$V-win32-x64.zip" desktop/out/QuickLaunch-win32-x64
if [ -z "${RCODESIGN:-}" ] && ! command -v rcodesign >/dev/null; then
  for c in /home/box/tools/apple-codesign-*/rcodesign "$HOME/.cargo/bin/rcodesign"; do [ -x "$c" ] && export RCODESIGN=$c && break; done
fi
scripts/sign-mac-dist.sh
for t in linux/amd64 linux/arm64 darwin/arm64 darwin/amd64 windows/amd64; do
  o=${t%/*} a=${t#*/} x=; [ "$o" = windows ] && x=.exe
  GOOS=$o GOARCH=$a CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X quicklaunch/internal/engine.BuildNumber=$BN" -o "dist/quicklaunch-cli-$V-$o-$a$x" ./cmd/quicklaunch
done
python3 extensions/scripts/build.py >/dev/null
EV=$(python3 -c 'import json;print(json.load(open("extensions/src/manifest.json"))["version"])')
for b in chrome edge opera firefox; do cp "extensions/out/quicklaunch-$b-$EV.zip" "dist/QuickLaunch-extension-$b-$EV.zip"; done
# store uploads: no pinned key (each store assigns the extension ID)
for b in chrome edge opera; do cp "extensions/out/quicklaunch-$b-$EV-store.zip" "dist/QuickLaunch-extension-$b-$EV-store.zip"; done
(cd dist && sha256sum -- * > SHA256SUMS)
cp dist/SHA256SUMS docs/DIST_SHA256SUMS.txt
cat dist/SHA256SUMS
