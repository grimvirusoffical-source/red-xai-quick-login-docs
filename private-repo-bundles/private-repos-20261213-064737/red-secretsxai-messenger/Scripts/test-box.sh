#!/usr/bin/env bash
# Box/CI unit tests: builds the host librsx from the same sources as the iOS framework, then runs the
# RSXKit Swift tests (wrapper round-trips, pairing, Lite, Full container interop with JF's Python SDK,
# red-X QR made by JF's Python encoder and read by librsx's C++ decoder, reveal state machine).
# Env: RSX_SRC (private rsx checkout), RSXM_PYTHON (python with numpy + Pillow), SWIFT (swift binary).
set -euo pipefail
HERE="$(cd "$(dirname "$0")/.." && pwd)"
export RSX_SRC="${RSX_SRC:-$HERE/../red-secretsxai}"
"$HERE/Scripts/sync-rsx.sh"
"$HERE/Scripts/build-rsx-host.sh"
LIB="$HERE/Vendor/host"
EXT=so; [ "$(uname)" = Darwin ] && EXT=dylib
export RSX_LIB="$LIB/librsx.$EXT" LD_LIBRARY_PATH="$LIB" DYLD_LIBRARY_PATH="$LIB" RSXM_RSX_SRC="$RSX_SRC"
export RSXM_PYTHON="${RSXM_PYTHON:-$(command -v python3)}"
cd "$HERE/Packages/RSXKit"
"${SWIFT:-swift}" test -Xlinker -L"$LIB" -Xlinker -rpath -Xlinker "$LIB"

# Embedded-Python host (Native/PyHost) test: same C code the app uses, against the host Python.
if [ "$(uname)" = Linux ] && [ -f /usr/include/python3.13/Python.h ]; then
  cd "$HERE"
  mkdir -p .build/pyshim/Python && echo '#include <Python.h>' > .build/pyshim/Python/Python.h
  gcc -Wall -Wextra -O1 -I.build/pyshim -I/usr/include/python3.13 Native/PyHost/PyHost.c Tests/pyhost/pyhost_test.c -lpython3.13 -o .build/pyhost_test
  SITE=$("$RSXM_PYTHON" -c "import numpy,os;print(os.path.dirname(os.path.dirname(numpy.__file__)))")
  OUT=.build/pyhost.png ./.build/pyhost_test /usr Python/bridge Python/app_packages /usr/lib/python3.13 /usr/lib/python3.13/lib-dynload "$SITE"
  "$RSXM_PYTHON" - <<'PY'
import ctypes
lib = ctypes.CDLL('Vendor/host/librsx.so'); d = open('.build/pyhost.png', 'rb').read()
buf = (ctypes.c_uint8 * len(d)).from_buffer_copy(d); out = ctypes.POINTER(ctypes.c_uint8)(); n = ctypes.c_size_t()
rc = lib.rsxi_decode_image(buf, ctypes.c_size_t(len(d)), ctypes.byref(out), ctypes.byref(n))
ok = rc == 0 and bytes(out[:n.value]) == bytes((i * 37 + 11) & 255 for i in range(600))
print("PyHost -> JF encoder -> librsx decoder round trip:", "ok" if ok else "FAILED"); raise SystemExit(0 if ok else 1)
PY
  rm -f .build/pyhost.png
fi
