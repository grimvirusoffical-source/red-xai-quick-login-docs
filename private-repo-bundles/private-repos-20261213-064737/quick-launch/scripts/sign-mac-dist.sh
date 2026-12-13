#!/usr/bin/env bash
# Signs the packaged macOS desktop apps (desktop/out/QuickLaunch-darwin-{arm64,x64}) from Linux and
# writes the signed artifacts to dist/:
#   1. ad-hoc codesign with rcodesign: hardened runtime on every executable, entitlements
#      (scripts/sign-mac-adhoc.sh), then an independent check (scripts/verify-mac-signature.py)
#   2. dist/QuickLaunch-<v>-darwin-<arch>.zip  (the signed .app, symlinks kept)
#   3. dist/QuickLaunch-<v>-macos-<arch>.rarxai signed with a Rotten Apple developer key, verified
# Developer key: QL_SIGN_HOME=<a QuickLaunch home with `quicklaunch keys import` done> (and
# QL_SIGN_ROOT=name=hex for verification) uses a real RA developer certificate. Without it the
# script uses a throwaway developer certificate from the FAKE dev store (RA *test* root, which no
# production launcher trusts) and writes the root's public key to dist/RARXAI_TEST_ROOT.txt.
# Ad-hoc is not Developer ID: for Gatekeeper, run scripts/mac-sign-notarize.sh on a Mac.
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
cd "$here"
V=$(sed -n 's/^const Version = "\(.*\)"/\1/p' internal/engine/*.go | sed -n 1p)
arches=${MAC_ARCHES:-"arm64 x64"}
mkdir -p dist bin
go build -o bin/quicklaunch ./cmd/quicklaunch
ql="$here/bin/quicklaunch"
bn=$(scripts/build-number.sh)   # the same number package.js put in CFBundleVersion
work=$(mktemp -d)
ds=
cleanup() { [ -n "$ds" ] && kill "$ds" 2>/dev/null; rm -rf "$work"; }
trap cleanup EXIT

if [ -n "${QL_SIGN_HOME:-}" ]; then
  export QUICKLAUNCH_HOME="$QL_SIGN_HOME"
  root=${QL_SIGN_ROOT:?set QL_SIGN_ROOT=name=hex (the RA root that issued the certificate) to verify}
  echo "rarxai: signing with the developer certificate in $QL_SIGN_HOME"
else
  export QUICKLAUNCH_HOME="$work/home" QUICKLAUNCH_SECRET_BACKEND=file QUICKLAUNCH_PASSPHRASE="sign-mac-dist-throwaway"
  port=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
  "$ql" dev-store --port "$port" > "$work/devstore.log" 2>&1 & ds=$!
  for _ in $(seq 100); do grep -q "FAKE DEV STORE" "$work/devstore.log" 2>/dev/null && break; sleep 0.1; done
  creds=$(grep -m1 -o '/[^ ]*devstore-credentials.json' "$work/devstore.log")
  j() { python3 -c "import json,sys;d=json.load(open(sys.argv[2]));print(eval('d'+sys.argv[1]))" "$1" "$creds"; }
  "$ql" keys import --key "$(j "['regular']['key']")" --cert "$(j "['regular']['cert']")" >/dev/null
  hex=$(j "['testRootHex']")
  root="ra-test=$hex"
  printf 'Rotten Apple TEST root (Ed25519 public key, hex) that signed the developer certificate used for\nthe QuickLaunch-*.rarxai files in this folder. TEST only: production launchers do not trust it.\nVerify: quicklaunch verify <file>.rarxai --root ra-test=%s\n%s\n' "$hex" "$hex" > dist/RARXAI_TEST_ROOT.txt
  echo "rarxai: signing with a throwaway developer certificate from the RA TEST root (dev store)"
fi

for a in $arches; do
  src="desktop/out/QuickLaunch-darwin-$a/QuickLaunch.app"
  [ -d "$src" ] || { echo "missing $src (run: cd desktop && node scripts/package.js darwin-$a)"; exit 1; }
  scripts/sign-mac-adhoc.sh "$src"
  python3 scripts/verify-mac-signature.py "$src" --require-runtime | tail -1
  python3 scripts/repro-archive.py zip "dist/QuickLaunch-$V-darwin-$a.zip" "$src"   # reproducible (SOURCE_DATE_EPOCH)
  t=macos-$a
  "$ql" pack "$src" --target "$t" --build "$bn" --version "$V" --out "dist/QuickLaunch-$V-$t.rarxai" >/dev/null
  "$ql" verify "dist/QuickLaunch-$V-$t.rarxai" --root "$root" >/dev/null
  echo "ok   dist/QuickLaunch-$V-darwin-$a.zip, dist/QuickLaunch-$V-$t.rarxai (verified)"
done
