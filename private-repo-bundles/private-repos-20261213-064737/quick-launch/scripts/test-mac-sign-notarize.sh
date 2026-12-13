#!/usr/bin/env bash
# Dry run of scripts/mac-sign-notarize.sh on Linux with stub Apple tools: checks the order of the
# codesign calls (inside out), the flags (Developer ID, hardened runtime, timestamp, entitlements),
# the notarytool/stapler/spctl steps, the outputs, and that no credential reaches the output.
# It cannot prove Apple accepts the result; that needs the real run on the Mac.
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
stub="$work/bin"; mkdir -p "$stub"; log="$work/calls.log"
mk() { printf '#!/usr/bin/env bash\n%s\n' "$2" > "$stub/$1"; chmod +x "$stub/$1"; }
mk codesign 'echo "codesign $*" >> '"$log"'; case "$*" in *-dvv*) echo "Authority=Developer ID Application: Test Person (NZPU8H843J)" >&2; echo "TeamIdentifier=NZPU8H843J" >&2; head -c 2000000 /dev/zero | tr "\\0" "x" | fold -w 100 >&2;; esac'
mk security 'echo "  1) ABCDEF \"Developer ID Application: Test Person (NZPU8H843J)\""; echo "  2) 123456 \"Developer ID Installer: Test Person (NZPU8H843J)\""'
mk xcrun 'echo "xcrun $*" >> '"$log"'; case "$1 $2" in "notarytool submit") echo "{\"status\":\"Accepted\",\"id\":\"sub-1\"}";; esac'
mk hdiutil 'echo "hdiutil $*" >> '"$log"'; for a; do last=$a; done; : > "$last"'
mk spctl 'echo "spctl $*" >> '"$log"
mk productbuild 'echo "productbuild $*" >> '"$log"'; for a; do last=$a; done; : > "$last"'
mk pkgutil 'echo "pkgutil $*" >> '"$log"
mk xattr 'true'
mk shasum 'shift 2; sha256sum "$@"'
mk ditto 'if [ "$1" = -x ]; then python3 -c "import zipfile,sys;zipfile.ZipFile(sys.argv[1]).extractall(sys.argv[2])" "$3" "$4"; elif [ "$1" = -c ]; then : > "${@: -1}"; else mkdir -p "$(dirname "$2")"; cp -a "$1" "$2"; fi'
app="$work/QuickLaunch.app"
export TMPDIR="$work/tmp"; mkdir -p "$TMPDIR"
if [ -d "$here/desktop/out/QuickLaunch-darwin-arm64/QuickLaunch.app" ]; then
  cp -a "$here/desktop/out/QuickLaunch-darwin-arm64/QuickLaunch.app" "$app"
else # small fixture when the desktop app is not built
  "$here/scripts/make-demo-app.sh" "$work/fx" com.grimvirus.quicklaunch >/dev/null; mv "$work/fx/Demo.app" "$app"
  mv "$app/Contents/MacOS/Demo" "$app/Contents/MacOS/QuickLaunch"; sed -i 's/>Demo</>QuickLaunch</g' "$app/Contents/Info.plist"
  mkdir -p "$app/Contents/Resources/engine" "$app/Contents/Frameworks/X.framework/Versions/A/Libraries" "$app/Contents/Frameworks/QuickLaunch Helper.app/Contents/MacOS"
  b="$app/Contents/MacOS/QuickLaunch"
  cp "$b" "$app/Contents/Resources/engine/quicklaunch"; cp "$b" "$app/Contents/Frameworks/X.framework/Versions/A/X"
  cp "$b" "$app/Contents/Frameworks/X.framework/Versions/A/Libraries/libx.dylib"; cp "$b" "$app/Contents/Frameworks/QuickLaunch Helper.app/Contents/MacOS/QuickLaunch Helper"
fi
export PATH="$stub:$PATH" QL_MAC_SIGN_TEST=1 APPLE_ID=qa@example.invalid APPLE_APP_PASSWORD=never-printed-test-value
out=$("$here/scripts/mac-sign-notarize.sh" --arch arm64 --pkg --zip --out "$work/o" "$app" 2>&1) || { echo "$out" | tail -30; echo "FAIL: script failed"; exit 1; }
fail() { echo "FAIL: $*"; echo "$out" | tail -20; exit 1; }
! grep -q never-printed-test-value <<<"$out" || fail "app-specific password printed"
grep -q 'Developer ID Application: Test Person (NZPU8H843J)' <<<"$out" || fail "identity not picked from keychain"
code=$(grep '^codesign --force' "$log" | grep -v '\.dmg$')
! grep -v -- '--options runtime --timestamp' <<<"$code" | grep -q . || fail "codesign without hardened runtime/timestamp"
! grep -v 'Developer ID Application: Test Person (NZPU8H843J)' <<<"$code" | grep -q . || fail "wrong identity"
# inside out: the app bundle is signed after every nested item
n_app=$(grep -n '^codesign --force' "$log" | grep -E 'QuickLaunch\.app$' | head -1 | cut -d: -f1)
n_last=$(grep -n '^codesign --force' "$log" | grep -E 'QuickLaunch\.app/' | tail -1 | cut -d: -f1)
[ -n "$n_app" ] && [ -n "$n_last" ] && [ "$n_app" -gt "$n_last" ] || fail "app signed before its contents"
grep -qE '^codesign --force.*entitlements\.mac\.devid\.plist .*QuickLaunch\.app$' "$log" || fail "app not signed with the Developer ID entitlements"
grep -qE '^codesign --force.*entitlements\.engine\.plist .*engine/quicklaunch$' "$log" || fail "engine not signed with its entitlements"
grep -qE '^codesign --force.*Helper\.app$' "$log" || fail "helper app not signed"
grep -q 'codesign --verify --deep --strict' "$log" || fail "no strict verify"
[ "$(grep -c '^xcrun notarytool submit' "$log")" = 3 ] || fail "want 3 notarisations (app, dmg, pkg)"
grep -q 'notarytool submit .* --wait' "$log" || fail "notarytool without --wait"
grep -q '^xcrun stapler staple .*QuickLaunch.app$' "$log" || fail "app not stapled"
grep -q '^xcrun stapler staple .*darwin-arm64.dmg$' "$log" || fail "dmg not stapled"
grep -q '^xcrun stapler staple .*darwin-arm64.pkg$' "$log" || fail "pkg not stapled"
grep -q '^spctl --assess --type execute' "$log" || fail "no spctl app check"
grep -q '^spctl --assess --type open --context context:primary-signature' "$log" || fail "no spctl dmg check"
grep -q '^spctl --assess --type install' "$log" || fail "no spctl pkg check"
grep -q '^productbuild .*--sign Developer ID Installer: Test Person (NZPU8H843J)' "$log" || fail "pkg not signed with the installer identity"
for f in dmg pkg zip; do ls "$work/o/darwin-arm64/"*"-darwin-arm64.$f" >/dev/null 2>&1 || fail "no .$f in darwin-arm64/"; done
[ -d "$work/o/darwin-arm64/QuickLaunch.app" ] || fail "no signed .app in darwin-arm64/"
# B1 regression: codesign -dvv writes far more than a pipe holds after the TeamIdentifier line; a
# `| grep -q` would SIGPIPE it and fail under pipefail
grep -q 'TeamIdentifier=NZPU8H843J' <<<"$out" || fail "team line not shown"
! grep -nE '\| *grep -q|\| *head( |$)' "$here/scripts/mac-sign-notarize.sh" || fail "pipeline ending in grep -q/head (SIGPIPE under pipefail)"
grep -q 'mktemp -d "${TMPDIR:-/tmp}/qlsign.XXXXXX"' "$here/scripts/mac-sign-notarize.sh" || fail "scratch not under TMPDIR"
[ -z "$(ls -A "$TMPDIR")" ] || fail "scratch left in TMPDIR"
# B2 regression: the second arch goes to its own folder, and a rerun replaces the .app instead of merging
mkdir -p "$app/Contents/Resources"; : > "$app/Contents/Resources/only-arm64.bin"
"$here/scripts/mac-sign-notarize.sh" --arch arm64 --no-dmg --no-notarize --out "$work/o3" "$app" >/dev/null 2>&1 || fail "arm64 run"
x64="$work/x64/QuickLaunch.app"; mkdir -p "$work/x64"; cp -a "$app" "$x64"; rm "$x64/Contents/Resources/only-arm64.bin"
"$here/scripts/mac-sign-notarize.sh" --arch x64 --no-dmg --no-notarize --out "$work/o3" "$x64" >/dev/null 2>&1 || fail "x64 run"
[ -f "$work/o3/darwin-arm64/QuickLaunch.app/Contents/Resources/only-arm64.bin" ] || fail "arm64 app changed by the x64 run"
[ ! -e "$work/o3/darwin-x64/QuickLaunch.app/Contents/Resources/only-arm64.bin" ] || fail "x64 app mixed with arm64 files"
rm "$app/Contents/Resources/only-arm64.bin"
"$here/scripts/mac-sign-notarize.sh" --arch arm64 --no-dmg --no-notarize --out "$work/o3" "$app" >/dev/null 2>&1 || fail "arm64 rerun"
[ ! -e "$work/o3/darwin-arm64/QuickLaunch.app/Contents/Resources/only-arm64.bin" ] || fail "rerun merged into the old .app"
# I1: --rarxai packs with a real build number (scripts/build-number.sh, or --build)
mk quicklaunch 'echo "quicklaunch $*" >> '"$log"'; if [ "$1" = pack ]; then for a; do last=$a; done; : > "$last"; fi'
QL_BUILD_NUMBER=37 QUICKLAUNCH="$stub/quicklaunch" "$here/scripts/mac-sign-notarize.sh" --arch arm64 --no-dmg --no-notarize --rarxai --out "$work/o4" "$app" >/dev/null 2>&1 || fail "rarxai run"
grep -qE "^quicklaunch pack .* --target macos-arm64 --version [^ ]+ --build 37 " "$log" || fail "rarxai without the build number"
want=$(python3 -c 'import plistlib,sys;v=str(plistlib.load(open(sys.argv[1],"rb")).get("CFBundleVersion",""));print(v if v.isdigit() else "")' "$app/Contents/Info.plist")
[ -n "$want" ] || want=$("$here/scripts/build-number.sh")
QUICKLAUNCH="$stub/quicklaunch" "$here/scripts/mac-sign-notarize.sh" --arch arm64 --no-dmg --no-notarize --rarxai --out "$work/o4" "$app" >/dev/null 2>&1 || fail "rarxai default run"
grep -qE -- "--build $want " "$log" || fail "rarxai default build number is not CFBundleVersion/commit count ($want)"
QUICKLAUNCH="$stub/quicklaunch" "$here/scripts/mac-sign-notarize.sh" --arch arm64 --no-dmg --no-notarize --rarxai --build 41 --out "$work/o4" "$app" >/dev/null 2>&1 || fail "rarxai --build run"
grep -q -- "--build 41 " "$log" || fail "--build not passed"
ls "$work/o4/darwin-arm64/"*-macos-arm64.rarxai >/dev/null 2>&1 || fail "no rarxai in darwin-arm64/"
# the keychain profile is the default credential source
unset APPLE_ID APPLE_APP_PASSWORD; : > "$log"
"$here/scripts/mac-sign-notarize.sh" --arch arm64 --out "$work/o2" "$app" >/dev/null 2>&1 || fail "profile run failed"
grep -q 'notarytool submit .* --keychain-profile quicklaunch-notary' "$log" || fail "keychain profile not used by default"
# refuses to run off a Mac without the test switch
if env -u QL_MAC_SIGN_TEST "$here/scripts/mac-sign-notarize.sh" "$app" >/dev/null 2>&1; then fail "ran on a non-Mac"; fi
# no credentials in the script itself
! grep -nE '(PASSWORD|password)=["'"'"']?[A-Za-z0-9]|-----BEGIN|[a-z]{4}-[a-z]{4}-[a-z]{4}-[a-z]{4}' "$here/scripts/mac-sign-notarize.sh" || fail "credential-looking value in the script"
[ -n "${SHOW_CALLS:-}" ] && grep "^codesign --force" "$log" | sed "s/.*NZPU8H843J) //"
echo "mac-sign-notarize dry run: ok ($(grep -c '^codesign --force' "$log") codesign calls)"
