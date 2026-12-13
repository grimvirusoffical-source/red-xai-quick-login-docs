#!/usr/bin/env bash
# repro-archive.py gives the same bytes for the same tree, whatever the files' mtimes, and keeps
# modes and symlinks (the dist desktop archives, QA L2).
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
w=$(mktemp -d); trap 'rm -rf "$w"' EXIT
mk() { rm -rf "$w/t"; mkdir -p "$w/t/App/b/c"; printf 'x' > "$w/t/App/a.txt"; printf '#!/bin/sh\n' > "$w/t/App/b/run"; chmod 755 "$w/t/App/b/run"
  printf 'y' > "$w/t/App/b/c/z"; ln -s b/run "$w/t/App/link"; touch -d "@$1" "$w/t/App/a.txt" "$w/t/App/b/c/z"; }
export SOURCE_DATE_EPOCH=1760000000
for k in zip tgz; do
  mk 1000000000; python3 "$here/scripts/repro-archive.py" $k "$w/1.$k" "$w/t/App"
  sleep 1; mk 1700000000; python3 "$here/scripts/repro-archive.py" $k "$w/2.$k" "$w/t/App"
  cmp -s "$w/1.$k" "$w/2.$k" || { echo "FAIL: $k not reproducible"; exit 1; }
done
python3 - "$w/1.zip" "$w/1.tgz" <<'PY'
import sys, zipfile, tarfile, stat
z = {i.filename: i for i in zipfile.ZipFile(sys.argv[1]).infolist()}
assert stat.S_ISLNK(z["App/link"].external_attr >> 16) and (z["App/b/run"].external_attr >> 16) & 0o111, "zip modes/links"
assert all(i.date_time[:3] == (2025, 10, 9) for i in z.values()), "zip dates"
t = {m.name: m for m in tarfile.open(sys.argv[2]).getmembers()}
assert t["App/link"].issym() and t["App/b/run"].mode & 0o111 and all(m.mtime == 1760000000 and m.uid == 0 for m in t.values()), "tar"
PY
echo "repro archives ok (zip and tar.gz identical across mtimes; modes and symlinks kept)"
