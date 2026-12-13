#!/usr/bin/env bash
# Signs packaged macOS apps from Linux (or any OS) with rcodesign (apple-codesign):
#   ad-hoc signature, hardened runtime on every executable, Electron entitlements, then verifies.
# Ad-hoc is NOT a Developer ID signature: Gatekeeper still blocks a downloaded copy, and it cannot be
# notarised. For the real thing run scripts/mac-sign-notarize.sh on a Mac with the Developer ID.
# usage: scripts/sign-mac-adhoc.sh path/to/QuickLaunch.app [...]
# env:   RCODESIGN (default: rcodesign on PATH)
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
R=${RCODESIGN:-$(command -v rcodesign || true)}
[ -x "$R" ] || { echo "rcodesign not found: cargo install apple-codesign, or download a release from https://github.com/indygreg/apple-platform-rs/releases (set RCODESIGN)"; exit 1; }
ent="$here/desktop/build/entitlements.mac.plist"
eng="$here/desktop/build/entitlements.engine.plist"
for app in "$@"; do
  app=${app%/}
  args=(sign --timestamp-url none --code-signature-flags runtime -e "$ent")
  # every nested bundle (helpers, frameworks) gets the hardened runtime and the same entitlements
  while IFS= read -r -d '' nb; do
    rel=${nb#"$app"/}
    args+=(--code-signature-flags "$rel:runtime" -e "$rel:$ent")
  done < <(find "$app/Contents/Frameworks" -maxdepth 1 \( -name '*.app' -o -name '*.framework' \) -print0)
  # loose executables inside frameworks (crash handler, updater) need the hardened runtime too
  while IFS= read -r -d '' x; do
    rel=${x#"$app"/}
    case "$rel" in */Contents/MacOS/*|Contents/MacOS/*|*.dylib|Contents/Resources/engine/*) continue;; esac
    magic=$(head -c4 "$x" | od -An -tx1 | tr -d ' \n')
    [ "$magic" = cffaedfe ] || continue
    # MH_EXECUTE (filetype 2) only, not the framework's own library
    ft=$(od -An -tu4 -j12 -N4 "$x" | tr -d ' ')
    [ "$ft" = 2 ] && args+=(--code-signature-flags "$rel:runtime")
  done < <(find "$app/Contents/Frameworks" -type f -perm -u+x -print0)
  args+=(--code-signature-flags "Contents/Resources/engine/quicklaunch:runtime" -e "Contents/Resources/engine/quicklaunch:$eng"
         --binary-identifier "Contents/Resources/engine/quicklaunch:com.grimvirus.quicklaunch.engine")
  "$R" "${args[@]}" "$app" > "$app.sign.log" 2>&1 || { tail -20 "$app.sign.log"; exit 1; }
  rm -f "$app.sign.log"
  echo "signed (ad-hoc, hardened runtime): $app"
done
