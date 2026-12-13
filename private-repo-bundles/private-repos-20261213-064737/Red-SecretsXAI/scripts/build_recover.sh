#!/usr/bin/env bash
# Build the read-only recovery tool against the freshly built librsx (atomic install).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; B="${1:-$ROOT/core/build-abi211}"
tmp="$(mktemp "$ROOT/core/build/.tmp-recover.XXXX")"
g++ -O2 -std=c++17 -I"$ROOT/core/include" -I"$ROOT/core/src" "$ROOT/core/tools/rsx_recover.cpp" -L"$B" -lrsx -Wl,-rpath,'$ORIGIN' -o "$tmp"
mv -f "$tmp" "$ROOT/core/build/rsx-recover"; echo "built core/build/rsx-recover"
