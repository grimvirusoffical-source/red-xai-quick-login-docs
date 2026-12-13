#!/usr/bin/env bash
# CLI end-to-end against the FAKE dev store (real ra-core in memory, fake money):
# login, keys, session, device registration, pack, upload, review paths, paid submit, secrets.
# Also checks that no key/token value ever shows up in QuickLaunch's output.
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
ql="$here/bin/quicklaunch"
[ -x "$ql" ] || (cd "$here" && go build -o bin/quicklaunch ./cmd/quicklaunch)
work=$(mktemp -d)
export QUICKLAUNCH_HOME="$work/home" QUICKLAUNCH_SECRET_BACKEND=file QUICKLAUNCH_PASSPHRASE="cli-e2e-only"
port=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
log="$work/out.log"
"$ql" dev-store --port "$port" > "$work/devstore.log" 2>&1 &
ds=$!
cleanup() { st=$?; [ $st -ne 0 ] && { echo "FAILED (exit $st); last output:"; tail -20 "$log" 2>/dev/null; }; kill $ds 2>/dev/null || true; rm -rf "$work"; }
trap cleanup EXIT
for _ in $(seq 50); do grep -q "FAKE DEV STORE" "$work/devstore.log" 2>/dev/null && break; sleep 0.1; done
creds=$(grep -m1 -o '/[^ ]*devstore-credentials.json' "$work/devstore.log")
j() { python3 -c "import json,sys;d=json.load(open('$creds'));print(eval('d'+sys.argv[1]))" "$1"; }
url="http://127.0.0.1:$port"
email=$(j "['regular']['email']"); pw=$(j "['password']")
totp() { curl -fsS "$url/fake/totp?email=$email"; }
run() { echo "+ quicklaunch $*" >> "$log"; "$ql" "$@" 2>&1 | tee -a "$log"; }

j "['regular']['apiKey']" | run login --url "$url" --key - >/dev/null
j "['regular']['token']" | run login --token - >/dev/null
run keys import --key "$(j "['regular']['key']")" --cert "$(j "['regular']['cert']")" >/dev/null
printf '%s\n' "$pw" | run login --email "$email" --code "$(totp)" >/dev/null
run device register --name "cli-e2e" --code "$(totp)" | grep -i "registered" >/dev/null
run whoami | grep "Red-XAI Account " >/dev/null
run plans | grep "qp_silver" >/dev/null
"$here/scripts/make-demo-app.sh" "$work/app" com.acme.clie2e 1.0.0 1 >/dev/null
run check "$work/app/Demo.app" >/dev/null
run pack "$work/app/Demo.app" --out "$work/demo.rarxai" | grep "rarxai" >/dev/null
# a wrong-arch Windows pack says why, in text and in --json (QA L3)
printf 'package main\nfunc main(){}\n' > "$work/h.go" && (cd "$work" && GOOS=windows GOARCH=arm64 CGO_ENABLED=0 go build -o h.exe h.go)
if "$ql" pack "$work/h.exe" --target windows-x64 --app-id a.b --out "$work/h.rarxai" 2>"$work/mm.err"; then echo "FAIL: wrong-arch pack accepted"; exit 1; fi
grep "arch_mismatch: --target windows-x64, but h.exe is built for windows-arm64" "$work/mm.err" >/dev/null || { echo "FAIL: arch mismatch without reason"; exit 1; }
"$ql" --json pack "$work/h.exe" --target windows-x64 --app-id a.b --out "$work/h.rarxai" 2>/dev/null >"$work/mm.json" || true
python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));assert d["ok"] is False and d["problems"][0]["code"]=="arch_mismatch",d' "$work/mm.json" || { echo "FAIL: --json lacks the problem"; exit 1; }
run verify "$work/demo.rarxai" --root "dev=$(j "['testRootHex']")" >/dev/null
up=$(run --json upload "$work/demo.rarxai")
build=$(printf '%s' "$up" | python3 -c 'import json,sys;t=sys.stdin.read();print(json.loads(t[t.index("{"):])["id"])')
pol=$(run review policy --build "$build")
echo "$pol" | grep "15" >/dev/null ; echo "$pol" | grep -i "FAKE MONEY" >/dev/null
# testdata path refused before 15 hours
if run review submit --build "$build" --path testdata > "$work/sub0" 2>&1; then echo "FAIL: testdata submit accepted without hours"; exit 1; fi
grep -q "of 15" "$work/sub0"
cat > "$work/listing.json" <<'L'
{"name": "Demo", "tagline": "A tiny demo", "description": "Demo is a tiny test app used by the QuickLaunch end-to-end script.", "genres": ["utilities"], "ageRating": "everyone"}
L
run listing validate "$work/listing.json" >/dev/null
run listing push --app com.acme.clie2e "$work/listing.json" >/dev/null
run review submit --build "$build" --path paid --code "$(totp)" | tee "$work/sub1" | grep -i "paid" >/dev/null
grep -qi "FAKE" "$work/sub1"
# secrets: set, list, run; values never printed
printf 'not-a-real-secret-123\n' | run secrets set CLI_E2E_SECRET >/dev/null
run secrets list | grep CLI_E2E_SECRET >/dev/null
run secrets run --env X=CLI_E2E_SECRET -- sh -c 'test "$(printf %s "$X" | sha256sum | cut -c1-16)" = '"$(printf %s not-a-real-secret-123 | sha256sum | cut -c1-16)"
run doctor >/dev/null || true
# no secret value in any output
for v in "$(j "['regular']['apiKey']")" "$(j "['regular']['token']")" "$pw" not-a-real-secret-123; do
  if grep -qF -- "$v" "$log"; then echo "FAIL: a secret value (${#v} chars) appeared in QuickLaunch output:"; grep -nF -- "$v" "$log" | cut -c1-60 | sed "s|$v|<SECRET>|g"; exit 1; fi
done
if grep -rqF --include=*.json -e "$(j "['regular']['token']")" "$QUICKLAUNCH_HOME"; then echo "FAIL: token in plain JSON"; exit 1; fi
echo "cli e2e ok (build $build, paid FAKE review)"
