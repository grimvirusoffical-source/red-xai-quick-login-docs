#!/usr/bin/env bash
# Developer ID signing and notarisation for the QuickLaunch desktop app. Runs ON A MAC (Xcode or the
# Command Line Tools) with the "Developer ID Application" (and, for --pkg, "Developer ID Installer")
# certificates in the login keychain. This script contains no credentials and never prints any.
#
# usage: scripts/mac-sign-notarize.sh [options] <QuickLaunch.app | QuickLaunch-<v>-darwin-<arch>.zip>
#   --arch arm64|x64      name used in the output files (default: from the input name, else uname -m)
#   --out DIR             where the signed artifacts go (default: ./dist-signed); each arch gets
#                         its own folder DIR/darwin-<arch>/ (so arm64 and x64 runs never mix)
#   --dmg / --no-dmg      build, sign, notarise and staple a .dmg (default: on)
#   --pkg                 also build a signed installer .pkg (needs "Developer ID Installer")
#   --zip                 also write a notarised .zip of the stapled .app
#   --no-notarize         sign and verify only (no upload to Apple)
#   --rarxai              afterwards re-pack the Developer-ID-signed app as a .rarxai with
#                         `quicklaunch pack` (needs a developer key imported with `quicklaunch keys import`)
#   --build N             build number for the .rarxai (default: $QL_BUILD_NUMBER, else the app's
#                         CFBundleVersion, which make-dist sets to the commit count, else
#                         scripts/build-number.sh)
#
# Scratch space (about 0.7 GB per run) is made under $TMPDIR (default /tmp).
#
# Signing identity (looked up in the keychain; nothing secret):
#   TEAM_ID=NZPU8H843J (default)   APP_IDENTITY / INSTALLER_IDENTITY to pick a certificate explicitly
#   (name or SHA-1 hash), otherwise the first valid "Developer ID Application/Installer: … (TEAM_ID)".
#
# Notary credentials, in this order (none of them are stored here):
#   NOTARY_PROFILE=<name>   a keychain profile made once with
#                           xcrun notarytool store-credentials <name> --apple-id … --team-id NZPU8H843J
#                           (it prompts for the app-specific password and keeps it in the keychain)
#   NOTARY_KEY=<path .p8> NOTARY_KEY_ID=<id> NOTARY_ISSUER=<uuid>      App Store Connect API key
#   APPLE_ID=<email> APPLE_APP_PASSWORD=<app-specific password>        (TEAM_ID as above)
#   default: NOTARY_PROFILE=quicklaunch-notary
set -euo pipefail
# Under pipefail, never end a pipeline in `grep -q` / `head`: they exit early, the writer gets SIGPIPE
# and the pipeline fails at random (QA B1). Capture the output first and match on that.

here=$(cd "$(dirname "$0")/.." && pwd)
TEAM_ID=${TEAM_ID:-NZPU8H843J}
out=./dist-signed build= arch= dmg=1 pkg=0 zip=0 notarize=1 rarxai=0 input=
while [ $# -gt 0 ]; do
  case $1 in
    --arch) arch=$2; shift ;;
    --out) out=$2; shift ;;
    --dmg) dmg=1 ;; --no-dmg) dmg=0 ;;
    --pkg) pkg=1 ;; --zip) zip=1 ;;
    --no-notarize) notarize=0 ;;
    --rarxai) rarxai=1 ;;
    --build) build=$2; shift ;;
    -h|--help) sed -n '2,30p' "$0"; exit 0 ;;
    -*) echo "unknown option $1" >&2; exit 2 ;;
    *) input=$1 ;;
  esac
  shift
done
[ -n "$input" ] || { echo "usage: $0 [options] QuickLaunch.app|QuickLaunch-…-darwin-<arch>.zip (see --help)" >&2; exit 2; }
if [ "$(uname -s)" != Darwin ] && [ -z "${QL_MAC_SIGN_TEST:-}" ]; then
  echo "this script runs on a Mac (codesign, notarytool, stapler, spctl). From Linux use scripts/sign-mac-dist.sh (ad-hoc)." >&2
  exit 1
fi
for t in codesign xcrun hdiutil spctl security ditto od; do command -v $t >/dev/null || { echo "missing $t (install Xcode or the Command Line Tools)" >&2; exit 1; }; done

ent_app="$here/desktop/build/entitlements.mac.devid.plist"
ent_engine="$here/desktop/build/entitlements.engine.plist"
for f in "$ent_app" "$ent_engine"; do [ -f "$f" ] || { echo "missing $f" >&2; exit 1; }; done

step() { printf '\n== %s\n' "$*"; }

identity() { # $1 = Application | Installer
  local kind=$1 policy=codesigning
  [ "$kind" = Installer ] && policy=basic
  local ids
  ids=$(security find-identity -v -p "$policy")
  sed -n "s/.*\"\(Developer ID $kind: .*($TEAM_ID)\)\"/\1/p" <<<"$ids" | sed -n 1p
}
APP_IDENTITY=${APP_IDENTITY:-$(identity Application)}
[ -n "$APP_IDENTITY" ] || { echo "no valid \"Developer ID Application: … ($TEAM_ID)\" certificate in the keychain (security find-identity -v -p codesigning)" >&2; exit 1; }
if [ $pkg = 1 ]; then
  INSTALLER_IDENTITY=${INSTALLER_IDENTITY:-$(identity Installer)}
  [ -n "$INSTALLER_IDENTITY" ] || { echo "--pkg: no \"Developer ID Installer: … ($TEAM_ID)\" certificate in the keychain" >&2; exit 1; }
fi
echo "signing identity: $APP_IDENTITY"

notary_args=()
if [ $notarize = 1 ]; then
  if [ -n "${NOTARY_KEY:-}" ]; then
    : "${NOTARY_KEY_ID:?NOTARY_KEY needs NOTARY_KEY_ID}" "${NOTARY_ISSUER:?NOTARY_KEY needs NOTARY_ISSUER}"
    notary_args=(--key "$NOTARY_KEY" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER"); echo "notary: App Store Connect API key $NOTARY_KEY_ID"
  elif [ -n "${APPLE_ID:-}" ]; then
    : "${APPLE_APP_PASSWORD:?APPLE_ID needs APPLE_APP_PASSWORD (an app-specific password)}"
    notary_args=(--apple-id "$APPLE_ID" --team-id "$TEAM_ID" --password "$APPLE_APP_PASSWORD"); echo "notary: Apple ID (app-specific password from the environment)"
  else
    notary_args=(--keychain-profile "${NOTARY_PROFILE:-quicklaunch-notary}"); echo "notary: keychain profile ${NOTARY_PROFILE:-quicklaunch-notary}"
  fi
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/qlsign.XXXXXX")
trap 'rm -rf "$work"' EXIT
mkdir -p "$out"; out=$(cd "$out" && pwd)

# --- input -----------------------------------------------------------------------------------------
case $input in
  *.zip) ditto -x -k "$input" "$work/in"; app=$(find "$work/in" -maxdepth 2 -name '*.app' -type d -print -quit) ;;
  *.app|*.app/) ditto "${input%/}" "$work/in/$(basename "${input%/}")"; app="$work/in/$(basename "${input%/}")" ;;
  *) echo "input must be a .app or a .zip holding one" >&2; exit 2 ;;
esac
[ -n "$app" ] && [ -d "$app/Contents" ] || { echo "no .app found in $input" >&2; exit 1; }
if [ -z "$arch" ]; then
  case $(basename "$input") in *arm64*) arch=arm64 ;; *x64*|*x86_64*|*amd64*) arch=x64 ;; *) arch=$(uname -m | sed 's/x86_64/x64/') ;; esac
fi
case $arch in arm64|x64) ;; *) echo "--arch must be arm64 or x64 (got $arch)" >&2; exit 2 ;; esac
out="$out/darwin-$arch"; mkdir -p "$out"   # one folder per arch: a second arch never lands on top of the first .app
echo "output folder: $out"
plist() { /usr/libexec/PlistBuddy -c "Print :$1" "$app/Contents/Info.plist" 2>/dev/null ||
  python3 -c 'import plistlib,sys;print(plistlib.load(open(sys.argv[1],"rb"))[sys.argv[2]])' "$app/Contents/Info.plist" "$1" 2>/dev/null || echo "$2"; }
name=$(plist CFBundleName "$(basename "$app" .app)")
ver=$(plist CFBundleShortVersionString 0)
mainexe=$(plist CFBundleExecutable "$(basename "$app" .app)")
base="$name-$ver-darwin-$arch"
xattr -cr "$app" 2>/dev/null || true   # quarantine/Finder attributes break signatures

# --- codesign, inside out --------------------------------------------------------------------------
sign() { # path [entitlements]
  local a=(--force --sign "$APP_IDENTITY" --options runtime --timestamp)
  [ -n "${2:-}" ] && a+=(--entitlements "$2")
  codesign "${a[@]}" "$1"
}
is_macho() { case $(head -c4 "$1" 2>/dev/null | od -An -tx1 | tr -d ' \n') in cffaedfe|cefaedfe|cafebabe) return 0 ;; esac; return 1; }

step "codesign (Developer ID, hardened runtime, secure timestamp)"
fwdir="$app/Contents/Frameworks"
# 1. loose Mach-O files inside frameworks and helpers: dylibs, crash handler, updater
if [ -d "$fwdir" ]; then
  while IFS= read -r -d '' f; do
    is_macho "$f" || continue
    case $f in */Contents/MacOS/*) continue ;; esac            # helper app executables: signed as bundles
    case $f in *.framework/Versions/*/*) [ "$(basename "$f")" = "$(basename "${f%%.framework/*}")" ] && continue ;; esac # framework main binary
    if [ -x "$f" ] && [[ $f != *.dylib ]]; then sign "$f" "$ent_app"; else sign "$f"; fi
  done < <(find "$fwdir" -type f -print0)
  # 2. frameworks
  while IFS= read -r -d '' f; do sign "$f"; done < <(find "$fwdir" -maxdepth 1 -name '*.framework' -print0)
  # 3. helper apps
  while IFS= read -r -d '' h; do sign "$h" "$ent_app"; done < <(find "$fwdir" -maxdepth 1 -name '*.app' -print0)
fi
# 4. the bundled engine (Go, needs no exceptions) and any other Mach-O in Resources / MacOS
while IFS= read -r -d '' f; do
  is_macho "$f" || continue
  [ "$f" = "$app/Contents/MacOS/$mainexe" ] && continue
  sign "$f" "$ent_engine"
done < <(find "$app/Contents/Resources" "$app/Contents/MacOS" -type f -print0)
# 5. the app itself
sign "$app" "$ent_app"

step "verify the signature"
codesign --verify --deep --strict --verbose=2 "$app"
sig=$(codesign -dvv "$app" 2>&1)
grep -E '^(Identifier|Authority|TeamIdentifier|Timestamp|Runtime Version|flags)' <<<"$sig" || true
case $'\n'"$sig"$'\n' in *$'\n'"TeamIdentifier=$TEAM_ID"$'\n'*) ;; *) echo "signed with the wrong team (want TeamIdentifier=$TEAM_ID)" >&2; exit 1 ;; esac
codesign -d --entitlements - --xml "$app" >/dev/null 2>&1

notarize() { # file
  [ $notarize = 1 ] || return 0
  step "notarise $(basename "$1") (notarytool submit --wait)"
  local log="$work/notary-$(basename "$1").json"
  xcrun notarytool submit "$1" "${notary_args[@]}" --wait --timeout 2h --output-format json > "$log" || true
  local status id
  status=$(/usr/bin/python3 -c 'import json,sys;print(json.load(open(sys.argv[1])).get("status",""))' "$log" 2>/dev/null || echo "")
  id=$(/usr/bin/python3 -c 'import json,sys;print(json.load(open(sys.argv[1])).get("id",""))' "$log" 2>/dev/null || echo "")
  echo "notary status: ${status:-unknown} (submission ${id:-?})"
  if [ "$status" != Accepted ]; then
    [ -n "$id" ] && xcrun notarytool log "$id" "${notary_args[@]}" || cat "$log"
    echo "notarisation failed" >&2; exit 1
  fi
}

made=()
# The .app's own ticket: notarise a zip of it, then staple the app (so the .app is good on its own,
# and the dmg/pkg/zip built from it carry a stapled app).
if [ $notarize = 1 ]; then
  ditto -c -k --keepParent "$app" "$work/$base-app.zip"
  notarize "$work/$base-app.zip"
  step "staple the app"
  xcrun stapler staple "$app"
  xcrun stapler validate "$app"
fi

if [ $zip = 1 ]; then
  ditto -c -k --keepParent "$app" "$out/$base.zip"; made+=("$out/$base.zip")
fi

if [ $dmg = 1 ]; then
  step "dmg"
  st="$work/dmg"; mkdir -p "$st"; ditto "$app" "$st/$(basename "$app")"; ln -s /Applications "$st/Applications"
  rm -f "$out/$base.dmg"
  hdiutil create -volname "$name" -srcfolder "$st" -fs HFS+ -format UDZO -ov "$out/$base.dmg" >/dev/null
  codesign --force --sign "$APP_IDENTITY" --timestamp "$out/$base.dmg"
  codesign --verify --verbose=2 "$out/$base.dmg"
  notarize "$out/$base.dmg"
  [ $notarize = 1 ] && { xcrun stapler staple "$out/$base.dmg"; xcrun stapler validate "$out/$base.dmg"; }
  made+=("$out/$base.dmg")
fi

if [ $pkg = 1 ]; then
  step "pkg"
  rm -f "$out/$base.pkg"
  productbuild --component "$app" /Applications --sign "$INSTALLER_IDENTITY" --timestamp "$out/$base.pkg"
  pkgutil --check-signature "$out/$base.pkg"
  notarize "$out/$base.pkg"
  [ $notarize = 1 ] && { xcrun stapler staple "$out/$base.pkg"; xcrun stapler validate "$out/$base.pkg"; }
  made+=("$out/$base.pkg")
fi

step "Gatekeeper (spctl)"
if [ $notarize = 1 ]; then
  spctl --assess --type execute --verbose=4 "$app"
  for f in "${made[@]}"; do
    case $f in
      *.dmg) spctl --assess --type open --context context:primary-signature --verbose=4 "$f" ;;
      *.pkg) spctl --assess --type install --verbose=4 "$f" ;;
    esac
  done
else
  echo "skipped: not notarised (--no-notarize), so Gatekeeper would refuse a downloaded copy"
fi

rm -rf "${out:?}/$(basename "$app")"      # ditto merges into an existing bundle: start clean
ditto "$app" "$out/$(basename "$app")"   # the signed (and stapled) .app itself
made+=("$out/$(basename "$app")")

if [ $rarxai = 1 ]; then
  step "rarxai (Rotten Apple package of the Developer-ID-signed app)"
  ql=${QUICKLAUNCH:-$(command -v quicklaunch || echo "$here/bin/quicklaunch")}
  [ -x "$ql" ] || { echo "--rarxai: quicklaunch CLI not found (set QUICKLAUNCH=…)" >&2; exit 1; }
  t=macos-$arch
  if [ -z "$build" ]; then # --build, else $QL_BUILD_NUMBER, else the app's CFBundleVersion (make-dist stamps it), else the commit count
    build=${QL_BUILD_NUMBER:-$(plist CFBundleVersion "")}
    case $build in ''|*[!0-9]*) build=$("$here/scripts/build-number.sh") ;; esac
  fi
  case $build in ''|*[!0-9]*) echo "--build must be a whole number (got $build)" >&2; exit 2 ;; esac
  echo "build number: $build"
  "$ql" pack "$out/$(basename "$app")" --target "$t" --version "$ver" --build "$build" --out "$out/$name-$ver-$t.rarxai"
  "$ql" verify "$out/$name-$ver-$t.rarxai" ${QL_VERIFY_ROOT:+--root "$QL_VERIFY_ROOT"}
  made+=("$out/$name-$ver-$t.rarxai")
fi

step "done"
( cd "$out" && for f in "${made[@]}"; do if [ -f "$f" ]; then shasum -a 256 "$(basename "$f")"; fi; done ) | tee "$out/SHA256SUMS-$base.txt"
printf '%s\n' "${made[@]}"
