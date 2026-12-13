#!/usr/bin/env bash
# Real Android build on this computer through the CLI: key create (vaulted), pack the sample project
# (direct aapt2/javac/d8 build), sign, apksigner verify, and the .rarxai wrapper (store gap today).
# Skips when the Android SDK or JDK is missing (quicklaunch android setup --accept-licenses).
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
ql="$here/bin/quicklaunch"
[ -x "$ql" ] || (cd "$here" && go build -o bin/quicklaunch ./cmd/quicklaunch)
work=$(mktemp -d); ds=
trap '[ -n "$ds" ] && kill $ds 2>/dev/null; rm -rf "$work"' EXIT
export QUICKLAUNCH_HOME="$work/home" QUICKLAUNCH_SECRET_BACKEND=file QUICKLAUNCH_PASSPHRASE="android-e2e-only"
if "$ql" android doctor | grep -q "missing:"; then echo "android e2e: skipped (toolchain incomplete; ANDROID_HOME=${ANDROID_HOME:-unset})"; exit 0; fi
# a throwaway Rotten Apple developer certificate (TEST root) from the FAKE dev store, for the .rarxai
port=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
"$ql" dev-store --port "$port" > "$work/ds.log" 2>&1 & ds=$!
for _ in $(seq 100); do grep -q "FAKE DEV STORE" "$work/ds.log" 2>/dev/null && break; sleep 0.1; done
creds=$(grep -m1 -o '/[^ ]*devstore-credentials.json' "$work/ds.log")
j() { python3 -c "import json,sys;d=json.load(open(sys.argv[2]));print(eval('d'+sys.argv[1]))" "$1" "$creds"; }
"$ql" keys import --key "$(j "['regular']['key']")" --cert "$(j "['regular']['cert']")" >/dev/null
"$ql" android key create --dname "CN=QuickLaunch e2e" > "$work/key.log"
sha=$("$ql" --json android key show | python3 -c 'import json,sys;print(json.load(sys.stdin)["certSha256"])')
[ ${#sha} = 64 ] || { echo "FAIL: key"; exit 1; }
set +e; "$ql" pack "$here/internal/engine/testdata/android-hello" --target android-arm64 > "$work/pack.log" 2>&1; st=$?; set -e
apk=$(ls "$QUICKLAUNCH_HOME"/builds/*.apk 2>/dev/null | head -1 || true)
[ -n "$apk" ] || { echo "FAIL: no apk"; cat "$work/pack.log"; exit 1; }
"$ql" android verify "$apk" | grep "$sha" >/dev/null || { echo "FAIL: apk not signed with the vaulted key"; exit 1; }
if [ $st = 0 ]; then res="packed .rarxai"; else grep -q "store gap" "$work/pack.log" || { cat "$work/pack.log"; echo "FAIL: pack"; exit 1; }; res="store gap reported (rarxai has no android platform yet)"; fi
pass=$("$ql" secrets get android.keystore_password)
if grep -rqaF -- "$pass" "$work/pack.log" "$work/key.log" "$QUICKLAUNCH_HOME" 2>/dev/null; then echo "FAIL: keystore password in clear"; exit 1; fi
echo "android e2e ok: $(basename "$apk") signed (cert $sha), $res"
