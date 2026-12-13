#!/usr/bin/env bash
# Builds the release artifacts into dist/: every command for every platform, the browser extension,
# and SHA256SUMS. Reproducible (-trimpath, no build id, fixed archive times). Publishes nothing.
#   scripts/build-dist.sh            version from VERSION
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION=$(tr -d ' \n' < VERSION)
OUT=dist
CMDS="ql ra-core ra-ca ra-mcp ra-backup ra-demo ra-launcher"
PLATFORMS="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64"
rm -rf "$OUT/rotten-apple-$VERSION-"* "$OUT/rotten-apple-extension-$VERSION.zip" "$OUT/SHA256SUMS" "$OUT/RELEASE-LABELS.tsv"
# descriptive filename slug per platform (labels: scripts/release-labels.py)
slug() { case $1 in darwin/arm64) echo mac-m1-arm64 ;; darwin/amd64) echo mac-intel-x64 ;; windows/amd64) echo windows-x64 ;; windows/arm64) echo windows-arm64 ;; linux/amd64) echo linux-x64 ;; linux/arm64) echo linux-arm64 ;; *) echo "build-dist: no slug for $1" >&2; exit 1 ;; esac; }
mkdir -p "$OUT"
export CGO_ENABLED=0 SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct 2>/dev/null || date +%s)}

for p in $PLATFORMS; do
  os=${p%/*} arch=${p#*/}
  name=rotten-apple-$VERSION-$(slug "$p")
  dir=$OUT/$name
  mkdir -p "$dir"
  ext=""; [ "$os" = windows ] && ext=.exe
  for c in $CMDS; do
    GOOS=$os GOARCH=$arch go build -trimpath -buildvcs=false -ldflags "-s -w -buildid=" -o "$dir/$c$ext" ./cmd/$c
  done
  cp README.md VERSION "$dir/"
  mkdir -p "$dir/legal" && cp legal/*.md "$dir/legal/"
  python3 - "$OUT" "$name" "$os" <<'PY'
import os, sys, tarfile, zipfile
out, name, osname = sys.argv[1:]
epoch = int(os.environ["SOURCE_DATE_EPOCH"])
src = os.path.join(out, name)
files = sorted(os.path.relpath(os.path.join(r, f), out) for r, _, fs in os.walk(src) for f in fs)
if osname == "windows":
    with zipfile.ZipFile(src + ".zip", "w", zipfile.ZIP_DEFLATED) as z:
        for f in files:
            zi = zipfile.ZipInfo(f, date_time=(1980, 1, 1, 0, 0, 0)); zi.external_attr = 0o755 << 16
            zi.compress_type = zipfile.ZIP_DEFLATED
            z.writestr(zi, open(os.path.join(out, f), "rb").read())
else:
    import gzip, io
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w", format=tarfile.PAX_FORMAT) as t:
        for f in files:
            ti = t.gettarinfo(os.path.join(out, f), f); ti.mtime = epoch; ti.uid = ti.gid = 0; ti.uname = ti.gname = ""
            with open(os.path.join(out, f), "rb") as fh: t.addfile(ti, fh)
    with open(src + ".tar.gz", "wb") as fh:
        with gzip.GzipFile(fileobj=fh, mode="wb", mtime=epoch, filename="") as g: g.write(buf.getvalue())
PY
  rm -rf "$dir"
  echo "built $name"
done

# browser extension (load unpacked or upload to a store; nothing is uploaded here)
python3 - "$OUT/rotten-apple-$VERSION-browser-extension.zip" <<'PY'
import os, sys, zipfile
dst = sys.argv[1]
skip = {"ext_test.go", "doc.go"}
with zipfile.ZipFile(dst, "w", zipfile.ZIP_DEFLATED) as z:
    paths = []
    for r, ds, fs in os.walk("extension"):
        ds[:] = [d for d in ds if d != "test"]
        paths += [os.path.join(r, f) for f in fs if f not in skip]
    for p in sorted(paths):
        zi = zipfile.ZipInfo(os.path.relpath(p, "extension"), date_time=(1980, 1, 1, 0, 0, 0)); zi.compress_type = zipfile.ZIP_DEFLATED
        z.writestr(zi, open(p, "rb").read())
PY
echo "built rotten-apple-$VERSION-browser-extension.zip"

( cd "$OUT" && find . -maxdepth 2 -type f \( -name '*.tar.gz' -o -name '*.zip' -o -name '*.rarxai' -o -name 'TEST-ROOT.pub' \) | sed 's|^\./||' | sort | xargs sha256sum > SHA256SUMS )
echo "== $OUT/SHA256SUMS"; cat "$OUT/SHA256SUMS"
# GitHub display labels for every published file (scripts/release.sh uploads with these)
( cd "$OUT" && python3 ../scripts/release-labels.py "$VERSION" $(awk '{print $2}' SHA256SUMS) SHA256SUMS > RELEASE-LABELS.tsv )
echo "== $OUT/RELEASE-LABELS.tsv"; cat "$OUT/RELEASE-LABELS.tsv"
