#!/usr/bin/env bash
# Builds Vendor/RSXCore.xcframework (static librsx + red-X image decoder) for iOS device + simulator
# from the byte-identical copy in Vendor/rsx-core. Run on a Mac with full Xcode.
#
# Compiled exactly like rsx's core/CMakeLists.txt source lists (RSX_SOURCES + RSX_IMAGE_SOURCES),
# with ONE substitution: src/util/hw_macos.cpp -> Native/ios-overrides/hw_ios_stub.cpp (IOKit is not
# in the iOS SDK). RSX_TEST_HOOKS is NOT defined (shipping behaviour). zlib comes from the iOS SDK.
set -euo pipefail
HERE="$(cd "$(dirname "$0")/.." && pwd)"
CORE="$HERE/Vendor/rsx-core"
OUT="$HERE/Vendor/RSXCore.xcframework"
WORK="$HERE/Vendor/rsx-objs"
MIN_IOS="${MIN_IOS:-17.0}"
[ -d "$CORE/src" ] || "$HERE/Scripts/sync-rsx.sh"

RSX_SOURCES=(
  util/wipe.cpp util/atomic_out.cpp util/hw_token.cpp util/hw_linux_tpm.cpp util/hw_windows.cpp
  hash/sha256.cpp hash/blake2b.cpp hash/sha512.cpp sig/ed25519.cpp mac/otp.cpp kdf/phc.cpp
  mac/hmac.cpp cipher/chacha20.cpp cipher/chacha20_simd.cpp cipher/feistel.cpp kdf/argon2id.cpp
  kdf/shamir.cpp format/stream.cpp format/legacy.cpp format/container.cpp archive/lz.cpp
  archive/archive.cpp archive/sanitize.cpp format/duress.cpp archive/preview.cpp
  session/session.cpp session/ratchet.cpp abi.cpp
)
IMAGE_SOURCES=( image/rs.cpp image/keyed.cpp image/png.cpp image/render.cpp image/img_capi.cpp image/decoder.cpp )
# Guard: fail loudly if JF's source list changes, so we never silently miss or add a file.
EXPECTED="$(printf '%s\n' "${RSX_SOURCES[@]}" util/hw_macos.cpp | sort)"
ACTUAL="$(sed -n '/set(RSX_SOURCES/,/)/p' "$CORE/CMakeLists.txt" 2>/dev/null | grep -o 'src/[^ ]*\.cpp' | sed 's#^src/##' | sort || true)"
if [ -n "$ACTUAL" ] && [ "$EXPECTED" != "$ACTUAL" ]; then
  echo "rsx core/CMakeLists.txt source list changed; update this script." >&2; diff <(echo "$EXPECTED") <(echo "$ACTUAL") >&2 || true; exit 1
fi

build_slice() {  # sdk arch target-triple
  local sdk="$1" arch="$2" triple="$3"
  local dir="$WORK/$sdk-$arch"
  rm -rf "$dir"; mkdir -p "$dir"
  local cxx; cxx="$(xcrun --sdk "$sdk" --find clang++)"
  local sysroot; sysroot="$(xcrun --sdk "$sdk" --show-sdk-path)"
  local flags=(-std=c++17 -O2 -fPIC -fvisibility=default -target "$triple" -isysroot "$sysroot"
               -I"$CORE/include" -I"$CORE/src" -DRSX_IMAGE_HAVE_ZLIB=1 -Wall -Wextra -Wno-unused-parameter)
  local objs=()
  for s in "${RSX_SOURCES[@]}" "${IMAGE_SOURCES[@]}"; do
    local o="$dir/$(echo "$s" | tr '/' '_').o"
    "$cxx" "${flags[@]}" -c "$CORE/src/$s" -o "$o"; objs+=("$o")
  done
  "$cxx" "${flags[@]}" -c "$HERE/Native/ios-overrides/hw_ios_stub.cpp" -o "$dir/hw_ios_stub.o"; objs+=("$dir/hw_ios_stub.o")
  libtool -static -o "$dir/librsx.a" "${objs[@]}"
}
build_slice iphoneos arm64 "arm64-apple-ios$MIN_IOS"
build_slice iphonesimulator arm64 "arm64-apple-ios$MIN_IOS-simulator"
build_slice iphonesimulator x86_64 "x86_64-apple-ios$MIN_IOS-simulator"
mkdir -p "$WORK/iphonesimulator-fat"
lipo -create "$WORK/iphonesimulator-arm64/librsx.a" "$WORK/iphonesimulator-x86_64/librsx.a" -output "$WORK/iphonesimulator-fat/librsx.a"

HDRS="$WORK/headers"; rm -rf "$HDRS"; mkdir -p "$HDRS"
cp "$CORE/include/rsx.h" "$CORE/include/rsx_image_exp.h" "$HDRS/"
rm -rf "$OUT"
xcodebuild -create-xcframework \
  -library "$WORK/iphoneos-arm64/librsx.a" -headers "$HDRS" \
  -library "$WORK/iphonesimulator-fat/librsx.a" -headers "$HDRS" \
  -output "$OUT"
echo "Built $OUT"
