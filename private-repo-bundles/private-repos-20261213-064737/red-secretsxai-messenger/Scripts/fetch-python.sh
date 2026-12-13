#!/usr/bin/env bash
# bash 3.2 compatible (macOS /bin/bash).
# Fetches the embedded-Python pieces (pinned + sha256-checked) and unpacks them into Vendor/python.
#   Python.xcframework  BeeWare Python-Apple-support 3.14-b15 (Python 3.14.x, iOS)
#   numpy 2.5.2.post1   iOS wheels from the BeeWare channel (no iOS wheels on PyPI)
#   Pillow 13.0.0       iOS wheels from PyPI
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DL="$ROOT/Vendor/downloads"; OUT="$ROOT/Vendor/python"
mkdir -p "$DL" "$OUT"

SUPPORT=Python-3.14-iOS-support.b15.tar.gz
SUPPORT_URL="https://github.com/beeware/Python-Apple-support/releases/download/3.14-b15/$SUPPORT"
SUMS="543c275cf92687e6a89d11e30ffe864ce2cddfd66329103d692dc7aec2fb1a47  $SUPPORT
45c17fefb691afed2ced1f58100f14cad5daf9874d8b6683cae1c4efdeb90169  numpy-2.5.2.post1-cp314-cp314-ios_17_0_arm64_iphoneos.whl
c5c3057efe1dd428193993ff98dca84ddb34ffddb9c3577e565990c1f665ac1a  numpy-2.5.2.post1-cp314-cp314-ios_17_0_arm64_iphonesimulator.whl
44629d4498c9cb6b2051806155f22141df0d8a929c56134b166655232dfb2f8c  pillow-13.0.0-cp314-cp314-ios_13_0_arm64_iphoneos.whl
bf97ba1b5542050e9b0c74e632323b6d8136cc99d64e193abebee22fe6013c76  pillow-13.0.0-cp314-cp314-ios_13_0_arm64_iphonesimulator.whl"
sha() { if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }

[ -f "$DL/$SUPPORT" ] || curl -fL --retry 3 -o "$DL/$SUPPORT" "$SUPPORT_URL"

wheel() { # pkg version platform index
  local pat="$1-$2-cp314-cp314-$3.whl"
  [ -f "$DL/$pat" ] && return
  python3 -m pip download "$1==$2" --no-deps --only-binary=:all: --python-version 3.14 \
    --implementation cp --abi cp314 --platform "$3" --index-url "$4" -d "$DL" -q
}
for p in ios_17_0_arm64_iphoneos ios_17_0_arm64_iphonesimulator; do
  wheel numpy 2.5.2.post1 "$p" https://pypi.anaconda.org/beeware/simple
done
for p in ios_13_0_arm64_iphoneos ios_13_0_arm64_iphonesimulator; do
  wheel pillow 13.0.0 "$p" https://pypi.org/simple
done

echo "$SUMS" | while read -r want f; do
  got=$(sha "$DL/$f"); [ "$got" = "$want" ] || { echo "checksum mismatch: $f" >&2; exit 1; }
done
echo "checksums ok"

rm -rf "$OUT/Python.xcframework" "$OUT/wheels"
tmp=$(mktemp -d); tar -xzf "$DL/$SUPPORT" -C "$tmp"
mv "$tmp/Python.xcframework" "$OUT/"; cp "$tmp/VERSIONS" "$OUT/VERSIONS"; rm -rf "$tmp"
for plat in iphoneos iphonesimulator; do
  d="$OUT/wheels/$plat"; mkdir -p "$d"
  for w in "$DL"/*"_${plat}.whl"; do (cd "$d" && unzip -qo "$w"); done
  rm -rf "$d"/*.dist-info/RECORD
done
echo "Vendor/python ready:"; cat "$OUT/VERSIONS"
