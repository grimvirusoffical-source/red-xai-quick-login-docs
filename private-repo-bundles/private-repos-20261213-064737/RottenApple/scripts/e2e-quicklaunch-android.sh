#!/usr/bin/env bash
# End to end: QuickLaunch's CLI (built from QL_DIR against THIS rotten-apple tree) builds and signs the
# Android sample, packs it as .rarxai and uploads it to a throwaway dev store (real ra-core in memory).
# Needs: a JDK and an Android SDK (ANDROID_HOME, default /home/box/tools/android-sdk) with build-tools
# and platforms;android-35. Exit 0 = the store accepted the Android package. Prints no secrets.
set -euo pipefail
RA_DIR=$(cd "$(dirname "$0")/.." && pwd)
QL_DIR=${QL_DIR:-$RA_DIR/../quicklaunch}
export ANDROID_HOME=${ANDROID_HOME:-/home/box/tools/android-sdk}
export ANDROID_SDK_ROOT=$ANDROID_HOME
work=$(mktemp -d)
cleanup() { [ -n "${store_pid:-}" ] && kill "$store_pid" 2>/dev/null; rm -rf "$work"; }
trap cleanup EXIT
[ -d "$QL_DIR/cmd/quicklaunch" ] || { echo "SKIP: no QuickLaunch checkout at $QL_DIR"; exit 0; }
# against the rotten-apple next to QuickLaunch (go.mod replace), not QuickLaunch's local pin
[ "$(cd "$QL_DIR/.." && pwd)/rotten-apple" = "$RA_DIR" ] || echo "note: QuickLaunch builds against $QL_DIR/../rotten-apple"
(cd "$QL_DIR" && GOWORK=off go build -o "$work/quicklaunch" ./cmd/quicklaunch)
ql() { QUICKLAUNCH_HOME="$work/home" QUICKLAUNCH_SECRET_BACKEND=file QUICKLAUNCH_PASSPHRASE=e2e-only "$work/quicklaunch" "$@"; }
port=$(( 20000 + RANDOM % 20000 ))
"$work/quicklaunch" dev-store --port "$port" >"$work/store.log" 2>&1 & store_pid=$!
for _ in $(seq 1 100); do grep -q "devstore-credentials.json" "$work/store.log" && break; sleep 0.1; done
creds=$(grep -o '/[^ ]*devstore-credentials.json' "$work/store.log" | head -1)
[ -f "$creds" ] || { echo "dev store did not start"; cat "$work/store.log"; exit 1; }
j() { python3 -c "import json,sys; d=json.load(open(sys.argv[1])); print(d['regular'][sys.argv[2]])" "$creds" "$1"; }
j apiKey | ql login --url "http://127.0.0.1:$port" --key - >/dev/null
j token | ql login --token - >/dev/null
ql keys import --key "$(j key)" --cert "$(j cert)" >/dev/null
# register this computer as an upload device: session sign-in (throwaway password, fake TOTP), then a
# fresh code for the registration (codes are single-use, so wait for the next one)
email=$(j email)
pw=$(python3 -c "import json,sys; print(json.load(open(sys.argv[1]))['password'])" "$creds")
totp() { curl -fsS "http://127.0.0.1:$port/fake/totp?email=$email"; }
c1=$(totp)
printf '%s\n' "$pw" | ql login --email "$email" --code "$c1" >/dev/null
for _ in $(seq 1 70); do c2=$(totp); [ "$c2" != "$c1" ] && break; sleep 1; done
ql device register --name e2e --code "$c2" >/dev/null
ql android doctor >/dev/null || true
ql android key create --dname "CN=Rotten Apple e2e" >/dev/null
ql --json pack "$QL_DIR/internal/engine/testdata/android-hello" --target android-arm64 --out "$work/hello.rarxai" >"$work/pack.json"
ql info "$work/hello.rarxai" >"$work/info.txt"
grep -A3 '"entry"' "$work/info.txt"
grep -q '"os": "android"' "$work/info.txt"
ql --json upload "$work/hello.rarxai" | tee "$work/upload.json"
grep -q '"state": "uploaded"' "$work/upload.json"
grep -q '"appId": "com.example.qlhello"' "$work/upload.json"
echo "E2E QUICKLAUNCH ANDROID OK"
