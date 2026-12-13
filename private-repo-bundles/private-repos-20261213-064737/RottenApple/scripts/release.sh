#!/usr/bin/env bash
# One-command release, to be run ONLY after QA sign-off and Josh's go-ahead.
#
#   scripts/release.sh             dry run: checks everything and prints what would be published
#   scripts/release.sh --publish   tags v$VERSION, pushes the tag, creates the GitHub release on
#                                  $RA_REPO (default grimvirusoffical-source/RottenApple) and uploads
#                                  dist/* with SHA256SUMS
#
# Needs: a clean main checkout, dist/ built by scripts/build-dist.sh, and a token with contents:write in
# INFECTEDNATION_GH_TOKEN (sent only in a request header; never printed). It does NOT change the
# repository's visibility: a private repository stays private.
set -euo pipefail
cd "$(dirname "$0")/.."
REPO=${RA_REPO:-grimvirusoffical-source/RottenApple}
VERSION=$(tr -d ' \n' < VERSION)
TAG=v$VERSION
PUBLISH=0; [ "${1:-}" = "--publish" ] && PUBLISH=1

fail() { echo "release: $*" >&2; exit 1; }
[ -z "$(git status --porcelain)" ] || fail "the working tree is not clean"
[ "$(git rev-parse --abbrev-ref HEAD)" = main ] || fail "not on main"
[ -f dist/SHA256SUMS ] || fail "dist/SHA256SUMS missing: run scripts/build-dist.sh"
( cd dist && sha256sum -c --quiet SHA256SUMS ) || fail "dist/ does not match SHA256SUMS"
grep -q "rotten-apple-$VERSION-" dist/SHA256SUMS || fail "dist/ was built for another version"
[ -f dist/RELEASE-LABELS.tsv ] || fail "dist/RELEASE-LABELS.tsv missing: run scripts/build-dist.sh"
git rev-parse -q --verify "refs/tags/$TAG" >/dev/null && fail "tag $TAG already exists"

assets=$(cd dist && awk '{print $2}' SHA256SUMS; echo SHA256SUMS)
echo "release $TAG of $REPO from $(git rev-parse --short HEAD)"
while IFS=$'\t' read -r f l; do echo "  asset: $f  [$l]"; done < dist/RELEASE-LABELS.tsv
if [ $PUBLISH = 0 ]; then echo "dry run only; add --publish after QA sign-off and Josh's go-ahead"; exit 0; fi

[ -n "${INFECTEDNATION_GH_TOKEN:-}" ] || fail "INFECTEDNATION_GH_TOKEN is not set"
api() { curl -fsS -H "Authorization: Bearer $INFECTEDNATION_GH_TOKEN" -H "Accept: application/vnd.github+json" "$@"; }
git tag -a "$TAG" -m "Rotten Apple $VERSION"
git push origin "$TAG"
body=$(python3 -c 'import json,sys; print(json.dumps({"tag_name":sys.argv[1],"name":sys.argv[3],"body":"See docs/STATUS.md (Known limitations) and dist SHA256SUMS.","draft":False,"prerelease":True}))' "$TAG" "$VERSION" "$(python3 scripts/release-labels.py --title "$VERSION")")
id=$(api -X POST "https://api.github.com/repos/$REPO/releases" -d "$body" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
for a in $assets; do
  lbl=$(awk -F'\t' -v f="$a" '$1==f{print $2}' dist/RELEASE-LABELS.tsv)
  [ -n "$lbl" ] || fail "no label for $a in dist/RELEASE-LABELS.tsv"
  api -X POST -H "Content-Type: application/octet-stream" --data-binary "@dist/$a" \
    "https://uploads.github.com/repos/$REPO/releases/$id/assets?name=$(basename "$a")&label=$(python3 -c 'import sys,urllib.parse;print(urllib.parse.quote(sys.argv[1]))' "$lbl")" >/dev/null
  echo "uploaded $a"
done
echo "released $TAG (prerelease) on $REPO"
