#!/usr/bin/env bash
# CI for Red-XAI Accounts: format, vet, Go tests (incl. real redxd conformance and headless-Chrome e2e),
# the OIDC flow tests, JS client tests against a live --dev server, and the secret scan.
#   RXA_SKIP_REDXD=1   skip the real RedX conformance test (needs ../redx-public or RXA_REDX_SRC)
#   RXA_SKIP_E2E=1     skip headless Chrome (otherwise required: RXA_REQUIRE_E2E=1 is set below)
set -euo pipefail
cd "$(dirname "$0")/.."
step() { printf '\n== %s\n' "$*"; }

step "gofmt"
bad=$(gofmt -l . | grep -v '^client/js/' || true)
if [ -n "$bad" ]; then echo "gofmt needed:"; echo "$bad"; exit 1; fi

step "go vet"
go vet ./...

step "go test (rules, store/RedX, accounts, OIDC/server, e2e, clients)"
export RXA_REQUIRE_E2E="${RXA_REQUIRE_E2E:-1}"
go test -count=1 ./...

step "JS: syntax of hosted pages"
for f in web/static/js/*.js; do node --check "$f"; done

step "JS client tests against a live --dev server"
bin=$(mktemp -d)/redxai-accounts
go build -o "$bin" ./cmd/redxai-accounts
port=$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')
dd=$(mktemp -d)
"$bin" --dev --offline-dns --store mem --listen "127.0.0.1:$port" --data-dir "$dd" >"$dd/server.log" 2>&1 &
pid=$!
trap 'kill $pid 2>/dev/null || true' EXIT
for _ in $(seq 1 50); do curl -fsS "http://127.0.0.1:$port/healthz" >/dev/null 2>&1 && break; sleep 0.1; done
(cd client/js && RXA_TEST_URL="http://127.0.0.1:$port" node --test test/)
kill $pid; trap - EXIT

step "production refuses the in-memory store"
if "$bin" --store mem --issuer https://accounts.example >/dev/null 2>&1; then echo "mem store accepted outside --dev"; exit 1; fi

step "secret scan"
scripts/secret-scan.sh

printf '\nCI passed.\n'
