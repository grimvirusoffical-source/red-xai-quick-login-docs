#!/usr/bin/env bash
# Archive + upload to TestFlight from a Mac with Xcode 26+ (App Store Connect requires the iOS 26 SDK+).
# Needs an App Store Connect API key (App Manager role). Pass its location via env; nothing is printed:
#   ASC_KEY_ID, ASC_ISSUER_ID, ASC_KEY_PATH (path to AuthKey_<id>.p8)
# The app record (com.redxai.secretsxai) must already exist in App Store Connect (web only).
set -euo pipefail
HERE="$(cd "$(dirname "$0")/.." && pwd)"; cd "$HERE"
: "${ASC_KEY_ID:?}"; : "${ASC_ISSUER_ID:?}"; : "${ASC_KEY_PATH:?}"
AUTH=(-allowProvisioningUpdates -authenticationKeyPath "$ASC_KEY_PATH" -authenticationKeyID "$ASC_KEY_ID" -authenticationKeyIssuerID "$ASC_ISSUER_ID")
Scripts/sync-rsx.sh
Scripts/build-rsx-xcframework.sh
Scripts/fetch-python.sh
command -v xcodegen >/dev/null && xcodegen generate --spec project.yml
ARCHIVE="$HERE/.build-archive/RedSecretsXAI.xcarchive"; rm -rf "$ARCHIVE"
xcodebuild -project RedSecretsXAI.xcodeproj -scheme RedSecretsXAI -configuration Release \
  -destination 'generic/platform=iOS' -archivePath "$ARCHIVE" "${AUTH[@]}" archive
xcodebuild -exportArchive -archivePath "$ARCHIVE" -exportOptionsPlist Config/ExportOptions.plist \
  -exportPath "$HERE/.build-archive/export" "${AUTH[@]}"
echo "Uploaded. In App Store Connect > TestFlight: answer export compliance (uses non-exempt, custom encryption),"
echo "add the tester, create an external group and turn on its public link (first external build needs Beta App Review)."
