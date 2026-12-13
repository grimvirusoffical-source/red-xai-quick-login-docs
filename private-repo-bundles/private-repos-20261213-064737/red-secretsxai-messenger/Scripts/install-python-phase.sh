#!/usr/bin/env bash
# Xcode Run Script phase (app target only, after Copy Bundle Resources, before Embed/sign).
# Puts the Python stdlib, numpy, Pillow, JF's unmodified redsecretsxai package and our bridge into the
# app bundle, then converts every .so into a signed framework (BeeWare utils.sh).
set -euo pipefail
PYXC="Vendor/python/Python.xcframework"
[ -d "$PROJECT_DIR/$PYXC" ] || { echo "error: run Scripts/fetch-python.sh first"; exit 1; }
case "$EFFECTIVE_PLATFORM_NAME" in
  -iphoneos) PLAT=iphoneos ;; -iphonesimulator) PLAT=iphonesimulator ;; *) echo "error: iOS only"; exit 1 ;;
esac
[ -d "$PROJECT_DIR/Python/app_packages/redsecretsxai" ] || { echo "error: run Scripts/sync-rsx.sh first"; exit 1; }

B="$CODESIGNING_FOLDER_PATH"
rm -rf "$B/app" "$B/app_packages" "$B/python"
mkdir -p "$B/app" "$B/app_packages"
rsync -a --exclude '__pycache__' "$PROJECT_DIR/Python/bridge/" "$B/app/"
rsync -a --exclude '__pycache__' --exclude 'tests' "$PROJECT_DIR/Python/app_packages/" "$B/app_packages/"
rsync -a --exclude '__pycache__' "$PROJECT_DIR/Vendor/python/wheels/$PLAT/" "$B/app_packages/"

# Unsigned CI compile checks (CODE_SIGNING_ALLOWED=NO) have no identity; ad-hoc sign the .so frameworks.
if [ -z "${EXPANDED_CODE_SIGN_IDENTITY:-}" ]; then EXPANDED_CODE_SIGN_IDENTITY="-"; EXPANDED_CODE_SIGN_IDENTITY_NAME="ad-hoc"; fi
source "$PROJECT_DIR/$PYXC/build/utils.sh"
# App Store rules: no loose libraries/executables, and every framework must declare an OS version its
# binary supports. Drop what the app never imports (static libs, headers, test modules) first.
eval "$(declare -f process_dylibs | sed '1s/process_dylibs/process_dylibs_orig/')"
process_dylibs() {
  local dir="$CODESIGNING_FOLDER_PATH/$2"
  find "$dir" \( -name '*.a' -o -name '*.h' -o -name '*.pyi' -o -name '*.dylib' -o -name '*.c' -o -name '*.pxd' \) -type f -delete 2>/dev/null || true
  find "$dir" -type d \( -name tests -o -name test -o -name include -o -name f2py -o -name __pycache__ \) -prune -exec rm -rf {} + 2>/dev/null || true
  find "$dir" -type f \( -name '*_tests*.so' -o -name '_test*.so' -o -name '_xxtestfuzz*.so' -o -name 'xx*.so' -o -name '_ctypes_test*.so' \) -delete 2>/dev/null || true
  # ITMS-91061: _hashlib/_ssl statically link OpenSSL (BoringSSL), which needs a privacy manifest.
  # BeeWare utils.sh installs <module>.xcprivacy found next to the .so as <framework>/PrivacyInfo.xcprivacy.
  # Copy (not move) from our committed Privacy/ dir so the cached Vendor tree is never modified.
  for m in _hashlib _ssl; do
    for so in "$dir"/$m.cpython-*.so; do
      [ -e "$so" ] || continue
      cp "$PROJECT_DIR/Privacy/OpenSSL.xcprivacy" "$dir/$m.xcprivacy"
    done
  done
  process_dylibs_orig "$@"
}
install_python "$PYXC" app
install_site_packages "$PYXC" app_packages

# numpy's iOS binaries target iOS 17; the stock framework plist says 13. Make the plist match, re-sign.
for fw in "$B"/Frameworks/*.framework; do
  case "$fw" in *"/Python.framework") continue;; esac
  [ -f "$fw/Info.plist" ] || continue
  plutil -replace MinimumOSVersion -string "17.0" "$fw/Info.plist"
  /usr/bin/codesign --force --sign "$EXPANDED_CODE_SIGN_IDENTITY" ${OTHER_CODE_SIGN_FLAGS:-} -o runtime --timestamp=none --preserve-metadata=identifier,entitlements,flags --generate-entitlement-der "$fw"
done
# Anything still not a bundle binary would be rejected at upload; fail here with a clear message.
if find "$B/python" "$B/app" -type f \( -name '*.a' -o -name '*.dylib' \) | grep -q .; then
  echo "error: loose libraries left in the app bundle"; find "$B/python" "$B/app" -type f \( -name '*.a' -o -name '*.dylib' \); exit 1
fi

# Verify the privacy manifests landed in the OpenSSL-linked frameworks.
for m in _hashlib _ssl; do
  if [ -f "$B/Frameworks/$m.framework/PrivacyInfo.xcprivacy" ]; then echo "privacy manifest OK: $m"; else echo "error: missing PrivacyInfo.xcprivacy in $m.framework"; exit 1; fi
done
