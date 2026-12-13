#!/usr/bin/env bash
# Ad-hoc sign LumiAI.app inside-out as ai.lumi.desktop, for builds without an Apple Developer ID.
#
# Electron's stock launcher is ad-hoc signed by its own build as "Electron". macOS has blocklisted that
# signature, so an app shipping it unchanged gets deleted on first launch. Re-signing every nested
# Mach-O, then every nested bundle (deepest first), then the app itself with our own identifier seals
# the whole bundle under ai.lumi.desktop. Usage: sign_mac_adhoc.sh path/to/LumiAI.app [identifier]
set -euo pipefail
APP="${1:?usage: sign_mac_adhoc.sh LumiAI.app [identifier]}"
ID="${2:-ai.lumi.desktop}"
test -d "$APP/Contents/MacOS" || { echo "not an app bundle: $APP" >&2; exit 1; }
xattr -cr "$APP"

# 1. every loose Mach-O file (dylibs, .node addons, uv, helper executables), deepest path first
find "$APP/Contents" -type f -print0 \
  | while IFS= read -r -d '' f; do
      if file -b "$f" | grep -q 'Mach-O'; then
        printf '%d\t%s\n' "$(tr -cd '/' <<<"$f" | wc -c)" "$f"
      fi
    done \
  | sort -t "$(printf '\t')" -k1,1nr \
  | cut -f2- \
  | while IFS= read -r f; do
      codesign --force --sign - --timestamp=none "$f"
    done

# 2. nested bundles (frameworks, helper apps, xpc, plugins), inside-out
find "$APP/Contents" -depth -type d \( -name '*.framework' -o -name '*.app' -o -name '*.xpc' -o -name '*.bundle' \) -print0 \
  | while IFS= read -r -d '' b; do
      printf '%d\t%s\n' "$(tr -cd '/' <<<"$b" | wc -c)" "$b"
    done \
  | sort -t "$(printf '\t')" -k1,1nr \
  | cut -f2- \
  | while IFS= read -r b; do
      codesign --force --sign - --timestamp=none "$b"
    done

# 3. the app itself, with our own identifier (not "Electron")
codesign --force --sign - --timestamp=none --identifier "$ID" "$APP"

codesign --verify --deep --strict --verbose=2 "$APP"
got="$(codesign -dv "$APP" 2>&1 | sed -n 's/^Identifier=//p')"
if [ "$got" != "$ID" ]; then
  echo "signed identifier is '$got', expected '$ID'" >&2
  exit 1
fi
echo "ad-hoc signed $APP as $ID"
