#!/usr/bin/env bash
# QuickLaunch's RedX connect against a real RedX host process (redxd built from RedX main 1844c23,
# release 0.4.3, default engine). Plays the console's part with an admin key made offline; never
# prints a key or the code. Covers: link -> /v1/connect/start -> unverified-app confirm -> approve ->
# `quicklaunch connect redx finish` (exchange + key check on the workspace) -> replay refused ->
# connections live -> `quicklaunch disconnect redx` revokes on RedX -> the key is dead.
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
ql="$here/bin/quicklaunch"
(cd "$here" && go build -o bin/quicklaunch ./cmd/quicklaunch)
rbin=${QL_REDX_BIN:-$here/../.ql-pins/bin}
src=${QL_REDX_SRC:-$here/../.ql-pins/redx-1844c23}
if [ ! -x "$rbin/redxd" ] || [ ! -x "$rbin/redx" ]; then
  [ -f "$src/go.mod" ] || { echo "redx e2e SKIPPED: no RedX build ($rbin) or source ($src)"; exit 0; }
  mkdir -p "$rbin" && (cd "$src" && CGO_ENABLED=0 go build -trimpath -ldflags "-X redx/host.Version=0.4.3+1844c23" -o "$rbin/" ./cmd/redxd ./cmd/redx)
fi
work=$(mktemp -d); rx=
cleanup() { st=$?; [ -n "$rx" ] && kill "$rx" 2>/dev/null; [ $st -ne 0 ] && { echo "FAILED (exit $st)"; tail -20 "$work/log" 2>/dev/null; tail -5 "$work/redxd.log" 2>/dev/null; }; rm -rf "$work"; }
trap cleanup EXIT
fail() { echo "FAIL: $*"; exit 1; }
umask 077
export QUICKLAUNCH_HOME="$work/home" QUICKLAUNCH_SECRET_BACKEND=file QUICKLAUNCH_PASSPHRASE="redx-e2e-only"
D="$work/redx-data"; mkdir -p "$D"
"$rbin/redx" key create --offline --data-dir "$D" --scope admin --db '*' --label qe2e --json 2>/dev/null \
  | python3 -c 'import json,sys; d=json.load(sys.stdin); k=d.get("key") or d.get("token"); open(sys.argv[1],"w").write("Authorization: Bearer "+k+"\n")' "$work/admin.hdr"
port=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
U="http://127.0.0.1:$port"
REDX_NO_BOOTSTRAP=1 REDX_NO_OPEN=1 REDX_LISTEN="127.0.0.1:$port" "$rbin/redxd" run --data-dir "$D" >"$work/redxd.log" 2>&1 & rx=$!
for _ in $(seq 100); do curl -fs "$U/healthz" >"$work/h.json" 2>/dev/null && break; sleep 0.1; done
python3 -c 'import json,sys; v=json.load(open(sys.argv[1]))["version"]; assert v.startswith("0.4.3"), v' "$work/h.json" || fail "healthz version"
api() { curl -s -o "$work/r.json" -w '%{http_code}' -H @"$work/admin.hdr" -H 'Content-Type: application/json' -X "$1" "$U$2" ${3:+--data "$3"}; }
j() { python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); print(eval(sys.argv[2]))' "$work/r.json" "$1"; }

"$ql" --json connect redx --host "$U" >"$work/begin.json" 2>>"$work/log"
read -r STATE START < <(python3 - "$work/begin.json" <<'PY'
import json,sys,urllib.parse
b=json.load(open(sys.argv[1])); q=dict(urllib.parse.parse_qsl(b["consoleUrl"].split("#/connect?",1)[1]))
assert q["provider"]=="quicklaunch" and len(q["pkce_challenge"])==43 and "verifier" not in b["consoleUrl"]
print(b["state"], json.dumps({"v":int(q["v"]),"provider":q["provider"],"state":q["state"],"pkce_challenge":q["pkce_challenge"],"host":q["host"],"name":q["name"]}))
PY
)
[ "$(api POST /v1/connect/start "$START")" = 201 ] || fail "start: $(cat "$work/r.json")"
[ "$(j 'd["provider"]["verified"]')" = False ] || fail "quicklaunch should be unverified"
RQ=$(j 'd["request_id"]'); WS=$(j 'd["defaults"]["workspace"]')
[ "$(api POST /v1/connect/approve "{\"request_id\":\"$RQ\"}")" = 400 ] && [ "$(j 'd["code"]')" = unknown_provider ] || fail "approve without typed confirm"
[ "$(api POST /v1/connect/approve "{\"request_id\":\"$RQ\",\"confirm\":\"quicklaunch\"}")" = 200 ] || fail "approve: $(cat "$work/r.json")"
j 'd["code"]' >"$work/code"
"$ql" connect redx finish --state "$STATE" <"$work/code" >>"$work/log" 2>&1 || fail "finish"
grep -q "RedX connected: workspace $WS on $U, scope write" "$work/log" || fail "finish output"
grep -q "^note:" "$work/log" && fail "the issued key could not read its workspace"
"$ql" connect redx finish --state "$STATE" <"$work/code" >>"$work/log" 2>&1 && fail "code replay accepted"
# RedX itself refuses the used code (status is checked before state and verifier)
python3 -c 'import json,sys; print(json.dumps({"code":open(sys.argv[1]).read().strip(),"pkce_verifier":"x"*43,"state":"y"*32}))' "$work/code" >"$work/replay.json"
[ "$(curl -s -o "$work/r.json" -w '%{http_code}' -H 'Content-Type: application/json' --data @"$work/replay.json" "$U/v1/connect/exchange")" = 409 ] && [ "$(j 'd["code"]')" = code_used ] || fail "RedX accepted a used code: $(cat "$work/r.json")"
# a cross-site browser request on the admin API is refused (RedX csrf check)
[ "$(curl -s -o /dev/null -w '%{http_code}' -H @"$work/admin.hdr" -H 'Content-Type: application/json' -H 'Origin: https://evil.example' -X POST "$U/v1/connect/deny" --data "{\"request_id\":\"$RQ\"}")" = 403 ] || fail "csrf"
"$ql" --json connections >"$work/c.json"
python3 -c 'import json,sys; r=[l for l in json.load(open(sys.argv[1])) if l["service"]=="redx"][0]; assert r["live"]=="ok" and "0.4.3" in r["detail"] and r["connection"]["revokePath"]=="/v1/connect/revoke", r' "$work/c.json" || fail "connections"
[ "$(api GET /v1/connect/apps)" = 200 ] && [ "$(j '[bool(a.get("revoked")) for a in d["apps"] if a["provider"]=="quicklaunch" and a["workspace"]=="'"$WS"'"]')" = "[False]" ] || fail "apps list: $(cat "$work/r.json")"
"$ql" disconnect redx >>"$work/log" 2>&1 || fail "disconnect"
grep -q "revoked on RedX" "$work/log" || fail "not revoked on RedX"
[ "$(api GET /v1/connect/apps)" = 200 ] && [ "$(j '[(bool(a.get("revoked")),a.get("revoked_by")) for a in d["apps"] if a["provider"]=="quicklaunch"]')" = "[(True, 'app')]" ] || fail "apps after revoke: $(cat "$work/r.json")"
# no RedX key in clear anywhere QuickLaunch wrote, nor in any output
! grep -rq "rx_live_" "$QUICKLAUNCH_HOME" "$work/log" "$work/begin.json" "$work/c.json" || fail "a RedX key in clear"
echo "redx e2e ok: RedX $(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["version"])' "$work/h.json") connect, exchange, key check, replay refused, revoke on disconnect"
