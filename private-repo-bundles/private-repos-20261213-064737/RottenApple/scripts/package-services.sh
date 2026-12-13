#!/usr/bin/env bash
# Packs the RedX macOS release (from ../redx/dist) into a TEST-signed .rarxai so the launcher can install it
# from a store ("Install RedX" in the connect flow). Output: dist/services/.
#
#   scripts/package-services.sh            uses a throwaway TEST CA made in a temp dir
#   RA_CA_DIR=path scripts/package-services.sh   uses an existing ra-ca directory (root.key, dev key/cert)
#
# TEST-signed means: only a launcher that pins the same TEST root accepts it, and --production refuses it.
# Gendragoon is not packed here: there is no macOS build of it available (see docs/CONNECT.md).
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT=$(pwd)
REDX_DIST=${REDX_DIST:-../redx/dist}
OUT=$ROOT/dist/services
mkdir -p "$OUT"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

go build -o "$work/bin/" ./cmd/ql ./cmd/ra-ca

ca=${RA_CA_DIR:-$work/ca}
if [ ! -f "$ca/root.key" ]; then
  "$work/bin/ra-ca" init --out "$ca" >/dev/null
fi
if [ ! -f "$ca/dev.key" ]; then
  "$work/bin/ra-ca" issue --root-key "$ca/root.key" --team RXT1 --name "RedX (test)" --out "$ca/dev" >/dev/null
fi

for arch in arm64 amd64; do
  src=$(ls -d "$REDX_DIST"/redx-*-darwin-$arch 2>/dev/null | sort | tail -1 || true)
  [ -n "$src" ] || { echo "no RedX darwin-$arch build in $REDX_DIST, skipped"; continue; }
  ver=$(basename "$src" | sed -E 's/^redx-([0-9.]+)-.*/\1/')
  app=$work/$arch/RedX.app
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
  cp "$src/redx-launcher" "$src/redxd" "$src/redx" "$app/Contents/MacOS/"
  [ -f "$src/redx.icns" ] && cp "$src/redx.icns" "$app/Contents/Resources/"
  cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.redxai.redx</string>
<key>CFBundleName</key><string>RedX</string>
<key>CFBundleExecutable</key><string>redx-launcher</string>
<key>CFBundleShortVersionString</key><string>$ver</string>
<key>CFBundleVersion</key><string>$(echo "$ver" | awk -F. '{print $1*10000+$2*100+$3}')</string>
<key>CFBundleIconFile</key><string>redx.icns</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSMinimumSystemVersion</key><string>12.0</string>
</dict></plist>
PLIST
  "$work/bin/ql" pack "$app" --key "$ca/dev.key" --cert "$ca/dev.cert.json" --team RXT1 --out "$OUT/redx-$ver-macos-$arch.test.rarxai"
  "$work/bin/ql" verify "$OUT/redx-$ver-macos-$arch.test.rarxai" --root "test=$(cat "$ca/root.pub"),test" >/dev/null
  echo "packed $OUT/redx-$ver-macos-$arch.test.rarxai (TEST-signed)"
done
cp "$ca/root.pub" "$OUT/TEST-ROOT.pub"
echo "TEST root public key: $OUT/TEST-ROOT.pub"
