#!/usr/bin/env bash
# Host (Linux/macOS) build of the SAME source set the iOS xcframework uses (hw_macos.cpp swapped for
# Native/ios-overrides/hw_ios_stub.cpp). Used only by the box/CI unit tests of the Swift wrapper.
# Output: Vendor/host/librsx.so (or .dylib)
set -euo pipefail
HERE="$(cd "$(dirname "$0")/.." && pwd)"
CORE="$HERE/Vendor/rsx-core"
[ -d "$CORE/src" ] || "$HERE/Scripts/sync-rsx.sh"
CXX="${CXX:-clang++}"
OUTDIR="$HERE/Vendor/host"; mkdir -p "$OUTDIR/obj"
SRCS=$(sed -n '/set(RSX_SOURCES/,/)/p' "$CORE/CMakeLists.txt" | grep -o 'src/[^ ]*\.cpp' | grep -v 'src/util/hw_macos.cpp')
IMG=$(sed -n '/set(RSX_IMAGE_SOURCES/,/)/p' "$CORE/CMakeLists.txt" | grep -o 'src/image/[^ ]*\.cpp')
EXT=so; LDF=(-shared -lpthread -lz); [ "$(uname)" = Darwin ] && { EXT=dylib; LDF=(-dynamiclib -lz); }
objs=()
for s in $SRCS $IMG; do
  o="$OUTDIR/obj/$(echo "$s" | tr '/' '_').o"
  "$CXX" -std=c++17 -O2 -fPIC -I"$CORE/include" -I"$CORE/src" -DRSX_IMAGE_HAVE_ZLIB=1 -c "$CORE/$s" -o "$o" &
  objs+=("$o")
done
wait
"$CXX" -std=c++17 -O2 -fPIC -DRSX_MESSENGER_HOST_TEST -c "$HERE/Native/ios-overrides/hw_ios_stub.cpp" -o "$OUTDIR/obj/hw_ios_stub.o"
"$CXX" "${LDF[@]}" -o "$OUTDIR/librsx.$EXT" "${objs[@]}" "$OUTDIR/obj/hw_ios_stub.o"
echo "Built $OUTDIR/librsx.$EXT"
