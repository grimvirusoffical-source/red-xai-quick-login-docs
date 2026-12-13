#!/usr/bin/env bash
# CLI end-to-end for Accounts, Secrets & Variables: items, masked list, env run, API tokens (shown
# once), MCP over stdio driven like an AI client, REST through `quicklaunch serve`, revoke, audit,
# and no value or token in the output of non-value commands or on disk in clear.
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
ql="$here/bin/quicklaunch"
[ -x "$ql" ] || (cd "$here" && go build -o bin/quicklaunch ./cmd/quicklaunch)
work=$(mktemp -d); srv=
cleanup() { st=$?; [ -n "$srv" ] && kill "$srv" 2>/dev/null; [ $st -ne 0 ] && { echo "FAILED (exit $st)"; tail -20 "$work/log" 2>/dev/null; }; rm -rf "$work"; }
trap cleanup EXIT
export QUICKLAUNCH_HOME="$work/home" QUICKLAUNCH_SECRET_BACKEND=file QUICKLAUNCH_PASSPHRASE="asv-e2e-only"
V1="pw-$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')"
V2="sk-$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')"
fail() { echo "FAIL: $*"; exit 1; }
run() { "$ql" "$@" 2>&1 | tee -a "$work/log"; }
printf '%s' "$V1" | run env set github - --kind account --username josh --url https://github.com >/dev/null
printf '%s' "$V2" | run env set OPENAI_API_KEY - >/dev/null
printf 'eu-west-1' | run env set REGION - --kind variable >/dev/null
l=$(run env list); grep -q "github .*account" <<<"$l" && grep -q "OPENAI_API_KEY" <<<"$l" || fail "list"
[ "$("$ql" env get OPENAI_API_KEY)" = "$V2" ] || fail "env get"
got=$("$ql" env run -- sh -c 'printf "%s|%s" "$OPENAI_API_KEY" "$REGION"'); [ "$got" = "$V2|eu-west-1" ] || fail "env run"
got=$("$ql" env run --only github -- sh -c 'printf "%s|%s" "$GITHUB_USERNAME" "$GITHUB_PASSWORD"'); [ "$got" = "josh|$V1" ] || fail "env run account"
RO=$("$ql" tokens create claude --scope read --expires 7d 2>/dev/null)
RW=$("$ql" tokens create cursor --scope read,write 2>/dev/null)
[[ $RO == qlat_* ]] && [[ $RW == qlat_* ]] || fail "tokens create"
run tokens list | grep "claude .*read .*active" >/dev/null || fail "tokens list"
# MCP over stdio, like an AI client
mcp() { QUICKLAUNCH_API_TOKEN=$1 "$ql" mcp; }
resp=$(printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"e2e","version":"1"}}}' \
  '{"jsonrpc":"2.0","method":"notifications/initialized"}' '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' \
  '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_item","arguments":{"name":"OPENAI_API_KEY"}}}' \
  '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"set_item","arguments":{"name":"X","value":"y"}}}' | mcp "$RO")
[ "$(wc -l <<<"$resp")" = 4 ] || fail "mcp: want 4 replies"
grep -q '"protocolVersion":"2025-06-18"' <<<"$resp" && grep -q '"get_item"' <<<"$resp" && grep -q "$V2" <<<"$resp" || fail "mcp initialize/list/get"
sed -n 4p <<<"$resp" | grep '"isError":true' >/dev/null || fail "read token wrote over MCP"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"set_item","arguments":{"name":"FROM_AI","value":"v","kind":"variable"}}}' | mcp "$RW" | grep '"FROM_AI"' >/dev/null || fail "mcp write"
# REST and MCP over HTTP through the local service
port=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
"$ql" serve --port "$port" > "$work/serve.log" 2>&1 & srv=$!
for _ in $(seq 50); do curl -fsS "http://127.0.0.1:$port/api/health" >/dev/null 2>&1 && break; sleep 0.1; done
curl -fsS -H "Authorization: Bearer $RO" "http://127.0.0.1:$port/v1/asv/items" | grep FROM_AI >/dev/null || fail "rest list"
[ "$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $RO" -X DELETE "http://127.0.0.1:$port/v1/asv/items/FROM_AI")" = 403 ] || fail "rest scope"
[ "$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $RO" -H 'Origin: https://evil.example' "http://127.0.0.1:$port/v1/asv/items")" = 403 ] || fail "rest origin"
curl -fsS -H "Authorization: Bearer $RW" -H 'Content-Type: application/json' -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"delete_item","arguments":{"name":"FROM_AI"}}}' "http://127.0.0.1:$port/mcp" | grep '"ok":true' >/dev/null || fail "mcp http delete"
# revoke cuts off both transports
id=$("$ql" --json tokens list | python3 -c 'import json,sys;print([t["ID"] for t in json.load(sys.stdin)["tokens"] if t["Name"]=="claude"][0])')
run tokens revoke "$id" >/dev/null
[ "$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $RO" "http://127.0.0.1:$port/v1/asv/items")" = 401 ] || fail "revoked token on REST"
if mcp "$RO" </dev/null >/dev/null 2>&1; then fail "revoked token started MCP"; fi
run audit | grep "mcp:.* get .*OPENAI_API_KEY" >/dev/null || fail "audit lacks the MCP read"
# no value or token in non-value output, nothing in clear on disk
for s in "$V1" "$V2" "$RO" "$RW"; do
  grep -qF -- "$s" "$work/log" && fail "value or token in command output"
  grep -rqaF -- "$s" "$QUICKLAUNCH_HOME" && fail "value or token in clear under the QuickLaunch home"
done
echo "asv e2e ok (items, env run, tokens, MCP stdio + HTTP, REST, scopes, revoke, audit, no plaintext)"
