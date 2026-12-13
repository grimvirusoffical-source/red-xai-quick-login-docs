#!/usr/bin/env bash
# The build number QuickLaunch's own packages carry: $QL_BUILD_NUMBER if set, otherwise the number of
# commits in this checkout (it grows with every commit and is the same on every clean checkout of a
# commit), otherwise 1. Used by make-dist (sign-mac-dist.sh) and mac-sign-notarize.sh --rarxai.
set -euo pipefail
if [ -n "${QL_BUILD_NUMBER:-}" ]; then echo "$QL_BUILD_NUMBER"; exit 0; fi
here=$(cd "$(dirname "$0")/.." && pwd)
n=$(git -C "$here" rev-list --count HEAD 2>/dev/null || true)
echo "${n:-1}"
