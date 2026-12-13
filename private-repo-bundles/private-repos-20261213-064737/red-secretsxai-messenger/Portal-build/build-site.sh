#!/usr/bin/env bash
# Assembles Portal-public/ (the only folder deployed to Cloudflare Pages): built assets only, no rsx source.
set -euo pipefail
HERE="$(cd "$(dirname "$0")/.." && pwd)"; P="$HERE/Portal"; O="$HERE/Portal-public"
rm -rf "$O"; mkdir -p "$O/rsx" "$O/py" "$O/vendor" "$O/.well-known"
"$HERE/Portal-build/build-rsx-wasm.sh" "$O/rsx" >/dev/null
cp "$P/rsx/rsx-api.js" "$P/rsx/redx.js" "$O/rsx/"
( cd /workspace/portal-build-tmp && node "$HERE/Portal-build/build-py-assets.mjs" "$O/py" >/dev/null )
cp /workspace/portal-build-tmp/node_modules/jsqr/dist/jsQR.js "$O/vendor/jsQR.js"
cp "$P/landing.html" "$P/privacy.html" "$P/support.html" "$P/tools.html" "$P/advertise.html" "$P/_headers" "$P/_redirects" "$O/"
cp "$P/.well-known/apple-app-site-association" "$O/.well-known/"
cp -R "$P/ads" "$O/ads"   # signed banner feed + images (Scripts/ads.py)
python3 -c "
from PIL import Image; im=Image.open('$HERE/App/Assets.xcassets/AppIcon.appiconset/icon-1024.png').convert('RGB'); im.resize((180,180)).save('$O/icon.png')"
python3 "$HERE/Portal-build/make-portal.py"
find "$O" -type f | sed "s#$O##" | sort
