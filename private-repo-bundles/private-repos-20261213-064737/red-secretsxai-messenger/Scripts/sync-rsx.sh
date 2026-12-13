#!/usr/bin/env bash
# Copies JF's Red-SecretsXAI sources into this project WITHOUT changing them.
#   core/src + core/include  -> Vendor/rsx-core          (compiled into RSXCore.xcframework)
#   redsecretsxai/ (Python)  -> Python/app_packages/      (the red-X QR encoder, run by embedded Python)
#   rsx.h / rsx_image_exp.h  -> Packages/RSXKit/.../include (byte-identical header copies)
# The copies are checked by sha256 against the source after copying.
# RSX_SRC points at the PRIVATE implementation checkout. Never publish Vendor/ or app_packages/.
set -euo pipefail
HERE="$(cd "$(dirname "$0")/.." && pwd)"
RSX_SRC="${RSX_SRC:-$HERE/../red-secretsxai}"
[ -f "$RSX_SRC/core/include/rsx.h" ] || { echo "RSX_SRC=$RSX_SRC is not a Red-SecretsXAI checkout" >&2; exit 1; }

mkdir -p "$HERE/Vendor/rsx-core" "$HERE/Python/app_packages"
rsync -a --delete "$RSX_SRC/core/src/" "$HERE/Vendor/rsx-core/src/"
rsync -a --delete "$RSX_SRC/core/include/" "$HERE/Vendor/rsx-core/include/"
rsync -a --delete --exclude '__pycache__' --exclude '*.pyc' \
      "$RSX_SRC/redsecretsxai/" "$HERE/Python/app_packages/redsecretsxai/"
cp "$RSX_SRC/core/CMakeLists.txt" "$HERE/Vendor/rsx-core/CMakeLists.txt"
cp "$RSX_SRC/core/include/rsx.h" "$HERE/Packages/RSXKit/Sources/CRsx/include/rsx.h"
cp "$RSX_SRC/core/include/rsx_image_exp.h" "$HERE/Packages/RSXKit/Sources/CRsxImage/include/rsx_image_exp.h"

# Verify the copies are byte-identical (no local edits are allowed to JF's code).
verify() { (cd "$1" && find . -type f ! -name '*.pyc' | LC_ALL=C sort | xargs sha256sum) ; }
diff <(verify "$RSX_SRC/core/src") <(verify "$HERE/Vendor/rsx-core/src") >/dev/null
diff <(verify "$RSX_SRC/redsecretsxai" | grep -v __pycache__) <(verify "$HERE/Python/app_packages/redsecretsxai") >/dev/null
cmp -s "$RSX_SRC/core/include/rsx.h" "$HERE/Packages/RSXKit/Sources/CRsx/include/rsx.h"

COMMIT="$(git -C "$RSX_SRC" rev-parse --short HEAD 2>/dev/null || echo unknown)"
DIRTY="$(git -C "$RSX_SRC" status --porcelain -- core/src core/include redsecretsxai 2>/dev/null | wc -l | tr -d ' ')"
printf 'rsx commit %s (uncommitted files in copied paths: %s)\nsynced %s\n' "$COMMIT" "$DIRTY" "$(date)" > "$HERE/Vendor/RSX_VERSION"
echo "Synced rsx $COMMIT into Vendor/ and Python/app_packages/ (byte-identical)."
