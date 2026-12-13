#!/usr/bin/env bash
# Compiles the UNMODIFIED rsx copy (Vendor/rsx-core) to WebAssembly for the portal.
# Same source lists as rsx core/CMakeLists.txt (RSX_SOURCES + RSX_IMAGE_SOURCES); nothing in rsx is edited.
# hw_* providers compile to their portable fallbacks under Emscripten (not __APPLE__/_WIN32/__linux__).
set -euo pipefail
HERE="$(cd "$(dirname "$0")/.." && pwd)"
CORE="$HERE/Vendor/rsx-core"
OUT="${1:-$HERE/Portal/rsx}"
source /workspace/tools-src/emsdk/emsdk_env.sh >/dev/null 2>&1
SRCS=$(sed -n '/set(RSX_SOURCES/,/)/p' "$CORE/CMakeLists.txt" | grep -o 'src/[^ ]*\.cpp')
IMG=$(grep -o 'set(RSX_IMAGE_SOURCES[^)]*)' "$CORE/CMakeLists.txt" | grep -o 'src/[^ ]*\.cpp')
mkdir -p "$OUT"
EXPORTS='["_malloc","_free","_rsx_abi_version","_rsx_random","_rsx_free","_rsx_wipe",
"_rsx_session_open","_rsx_session_close","_rsx_seal3","_rsx_open3",
"_rsx_shamir_share_len","_rsx_shamir_split","_rsx_shamir_combine",
"_rsx_phc_hash_password","_rsx_phc_verify_password","_rsx_sha256","_rsx_session_open",
"_rsxi_decode_image","_rsxi_free","_rsxi_strerror"]'
cd "$CORE"
em++ -std=c++17 -O3 -Iinclude -Isrc -D_GNU_SOURCE -include stdlib.h -DRSX_IMAGE_HAVE_ZLIB=1 -sUSE_ZLIB=1 -Wno-tautological-constant-out-of-range-compare \
  $SRCS $IMG \
  -sMODULARIZE=1 -sEXPORT_NAME=createRSX -sENVIRONMENT=web,worker,node \
  -sALLOW_MEMORY_GROWTH=1 -sINITIAL_MEMORY=64MB -sMAXIMUM_MEMORY=2GB -sSTACK_SIZE=1MB \
  -sFILESYSTEM=1 -sFORCE_FILESYSTEM=1 \
  -sEXPORTED_FUNCTIONS="$(echo $EXPORTS | tr -d '\n ')" \
  -sEXPORTED_RUNTIME_METHODS='["FS","HEAPU8","HEAPU32","HEAP32","getValue","setValue","UTF8ToString","stringToUTF8","lengthBytesUTF8"]' \
  -o "$OUT/rsx.js"
ls -la "$OUT"
