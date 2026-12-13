#!/usr/bin/env bash
# Local CI for the rottenapple module. Run from anywhere. Needs Go >= 1.22 and ../redx next to this
# directory (the real-redxd tests build the daemon from it into a temp dir).
#   RA_SKIP_REDXD=1  skip the tests that start a real redxd
#   RA_REDX_BIN=dir  use a release-built redxd/redx (e.g. RedX 0.4.3) instead; the real connect tests need it
#   RA_FUZZ=10s      also run each fuzz target for that long
#   RA_SKIP_NODE=1   skip the node tests (they also skip when node is not installed)
# Browser tests (webui/, launcher splash, extension popup) use headless Chrome and skip themselves
# when no Chrome is installed; the tests say so in -v output.
set -euo pipefail
cd "$(dirname "$0")/.."

echo "== gofmt"
bad=$(gofmt -l .)
if [ -n "$bad" ]; then echo "needs gofmt:"; echo "$bad"; exit 1; fi
echo "== public API index"
python3 scripts/gen-public-api.py --check

echo "== go vet"
go vet ./...

echo "== cross builds"
for os in linux darwin windows; do
  echo "   GOOS=$os"
  GOOS=$os GOARCH=amd64 go build -o /dev/null ./cmd/ql
  GOOS=$os GOARCH=amd64 go build -o /dev/null ./cmd/ra-core
  GOOS=$os GOARCH=amd64 go build -o /dev/null ./cmd/ra-ca
  GOOS=$os GOARCH=amd64 go build -o /dev/null ./cmd/ra-mcp
  GOOS=$os GOARCH=amd64 go build -o /dev/null ./cmd/ra-backup
  GOOS=$os GOARCH=amd64 go build -o /dev/null ./cmd/ra-demo
  GOOS=$os GOARCH=amd64 go build -o /dev/null ./cmd/ra-launcher
  GOOS=$os GOARCH=amd64 go build ./...
done
GOOS=darwin GOARCH=arm64 go build ./...
GOOS=darwin GOARCH=arm64 go vet ./launcher/... ./cmd/ra-launcher
GOOS=windows GOARCH=amd64 go vet ./launcher/... ./cmd/ra-launcher

echo "== go test -race"
go test -race -count=1 ./...

if [ -z "${RA_SKIP_NODE:-}" ] && command -v node >/dev/null 2>&1; then
  echo "== node tests (web UI libs, extension libs)"
  node --test webui/test/*.test.mjs extension/test/
else
  echo "== node tests SKIPPED (node not found or RA_SKIP_NODE set)"
fi

if command -v dotnet >/dev/null 2>&1; then
  echo "== Windows launcher shell (C#, compile only)"
  dotnet build launcher/shells/windows/RottenAppleLauncher.csproj -c Release --nologo -v q
else
  echo "== Windows launcher shell SKIPPED (no dotnet SDK)"
fi

if [ -n "${RA_QL_E2E:-}" ]; then
  echo "== QuickLaunch Android pack + upload (scripts/e2e-quicklaunch-android.sh)"
  scripts/e2e-quicklaunch-android.sh
else
  echo "== QuickLaunch Android e2e SKIPPED (set RA_QL_E2E=1; needs ../quicklaunch, a JDK and an Android SDK)"
fi

if [ -n "${RA_FUZZ:-}" ]; then
  echo "== fuzz ($RA_FUZZ each)"
  for t in FuzzParseManifest FuzzReadArchive FuzzParseContainer FuzzDataManifest FuzzOpenSigned; do
    go test -run xxx -fuzz "^$t\$" -fuzztime "$RA_FUZZ" ./rarxai
  done
  for t in FuzzParsePlist FuzzParseMachO; do
    go test -run xxx -fuzz "^$t\$" -fuzztime "$RA_FUZZ" ./quicklaunch
  done
  for t in FuzzVideo FuzzImage; do
    go test -run xxx -fuzz "^$t\$" -fuzztime "$RA_FUZZ" ./mediacheck
  done
  go test -run xxx -fuzz '^FuzzParseDeepLink$' -fuzztime "$RA_FUZZ" ./launcher
fi
echo "OK"
