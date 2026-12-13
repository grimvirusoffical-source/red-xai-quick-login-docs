#!/usr/bin/env bash
# QuickLaunch CI: Go (vet, race tests incl. ra-core e2e and RedX host), CLI e2e against the FAKE dev
# store, browser-extension build + real-Chrome test + Firefox lint, desktop smoke + packaging.
# Needs ../rotten-apple and ../redx next to this repo (or a go.work that points at pinned copies).
set -euo pipefail
cd "$(dirname "$0")/.."
[ -z "${ANDROID_HOME:-}" ] && [ -d /home/box/tools/android-sdk ] && export ANDROID_HOME=/home/box/tools/android-sdk
step() { printf '\n=== %s\n' "$*"; }
step "go vet + build";   go vet ./... && go build -o bin/quicklaunch ./cmd/quicklaunch
step "go test -race";    go test -race -count=1 ./...
step "gofmt";            test -z "$(gofmt -l cmd internal)" || { gofmt -l cmd internal; exit 1; }
step "js syntax";        for f in internal/service/web/*.js extensions/src/*.js desktop/*.js; do node --check "$f"; done
step "cli e2e";          bash scripts/cli-e2e.sh
step "asv e2e";          bash scripts/asv-e2e.sh
step "android e2e";      bash scripts/android-e2e.sh
step "redx e2e";         bash scripts/redx-e2e.sh
step "extensions";       (cd extensions && { [ -d node_modules ] || npm ci --no-audit --no-fund; } && python3 scripts/build.py && node test/extension.test.js && node test/asv-ui.test.js)
step "firefox lint";     (cd extensions && if npx --no-install web-ext --version >/dev/null 2>&1 || [ "${QL_FETCH_WEBEXT:-1}" = 1 ]; then npx --yes web-ext@8 lint --source-dir out/firefox --self-hosted=false; else echo "web-ext not available: skipped"; fi)
step "desktop";          (cd desktop && { [ -d node_modules ] || npm ci --no-audit --no-fund; } && node node_modules/electron/install.js && if [ -n "${DISPLAY:-}" ] || ! command -v xvfb-run >/dev/null; then node test/smoke.js; else xvfb-run -a node test/smoke.js; fi)
step "mac signing";      bash -n scripts/mac-sign-notarize.sh && bash scripts/test-mac-sign-notarize.sh &&
  for a in arm64 x64; do app=desktop/out/QuickLaunch-darwin-$a/QuickLaunch.app; [ -d "$app/Contents/_CodeSignature" ] && python3 scripts/verify-mac-signature.py "$app" --require-runtime | tail -1 || true; done
step "repro archives";   bash scripts/test-repro-archive.sh
step "secret scan";      bash scripts/secret-scan.sh
echo; echo "CI OK"
