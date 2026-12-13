#!/usr/bin/env bash
# make-demo-app.sh DIR APPID [VERSION] [BUILD]: a tiny real macOS (arm64) .app for tests.
set -euo pipefail
dir=$1 app=$2 ver=${3:-1.0.0} build=${4:-1}
here=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$dir/Demo.app/Contents/MacOS"
src=$(mktemp -d)
printf 'package main\nfunc main(){}\n' > "$src/main.go"
(cd "$src" && printf 'module demo\ngo 1.22\n' > go.mod && GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 GOFLAGS= go build -ldflags "-s -w" -o "$dir/Demo.app/Contents/MacOS/Demo" .)
rm -rf "$src"
cat > "$dir/Demo.app/Contents/Info.plist" <<PL
<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>$app</string><key>CFBundleName</key><string>Demo</string><key>CFBundleExecutable</key><string>Demo</string>
<key>CFBundleShortVersionString</key><string>$ver</string><key>CFBundleVersion</key><string>$build</string><key>LSMinimumSystemVersion</key><string>13.0</string><key>CFBundlePackageType</key><string>APPL</string></dict></plist>
PL
echo "$dir/Demo.app"
