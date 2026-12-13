#!/usr/bin/env bash
# Fails if anything that looks like a credential is in the files git would commit, or in the build
# outputs that get shipped: dist/, bin/, desktop/out/ (the unpacked desktop apps, so what is inside
# the zips/rarxai is covered) and extensions/out/. Binary files are scanned as bytes.
# With QL_SCAN_STORE=1 it also looks for the exact values of the secrets in the local QuickLaunch
# store in all of those files (values stay in this process's memory; only names are printed).
set -euo pipefail
cd "$(dirname "$0")/.."
files=$(git ls-files -co --exclude-standard)
pat='(ra_sk_[A-Za-z0-9]{16,}|ra_pat_[A-Za-z0-9]{16,}|qlui_[A-Za-z0-9]{16,}|qlext_[A-Za-z0-9]{16,}|ghp_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|gho_[A-Za-z0-9]{30,}|AKIA[0-9A-Z]{16}|(^|[^/])-----BEGIN [A-Z ]*PRIVATE KEY-----|xox[abp]-[A-Za-z0-9-]{20,}|sk-[A-Za-z0-9]{32,})'
# build outputs: exact token shapes (a binary's string table puts literals side by side, so a bare
# prefix such as ra_sk_ followed by another literal must not count)
binpat='(ra_sk_[a-z]+_[A-Za-z0-9]{40,}|ra_pat_[A-Za-z0-9_-]{40,}|qlui_[0-9a-f]{48}|qlext_[0-9a-f]{48}|ghp_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{60,}|gho_[A-Za-z0-9]{36}|AKIA[0-9A-Z]{16}[^0-9A-Z]|-----BEGIN [A-Z ]*PRIVATE KEY-----[A-Za-z0-9+/=\s]{40}|xox[abp]-[0-9]{8,}-[A-Za-z0-9-]{20,}|(^|[^A-Za-z0-9-])sk-(proj-|svcacct-|admin-)?[A-Za-z0-9_]{32,})'
bad=0
while IFS= read -r f; do
  [ -f "$f" ] || continue
  case "$f" in *.png|*.ico|*.icns|*.jpg|package-lock.json) continue;; esac
  if grep -IEnq "$pat" "$f"; then echo "possible secret in $f:"; grep -IEno "$pat" "$f" | sed -E 's/(:[^:]{0,12}).*/\1…/' ; bad=1; fi
done <<< "$files"
outs=(); for d in dist bin desktop/out extensions/out; do [ -d "$d" ] && outs+=("$d"); done
if [ ${#outs[@]} -gt 0 ]; then
  # -a: treat binaries as text; -o with a short prefix so a hit never prints the value
  hits=$(rg -a -l --no-ignore --hidden -e "$binpat" "${outs[@]}" 2>/dev/null || true)
  if [ -n "$hits" ]; then
    while IFS= read -r f; do echo "possible secret in build output $f:"; rg -a -o --no-ignore -e "$binpat" "$f" | head -3 | sed -E 's/^(.{0,10}).*/\1…/'; done <<< "$hits"
    bad=1
  fi
fi
if [ "${QL_SCAN_STORE:-0}" = 1 ] && [ -x bin/quicklaunch ]; then
  QL=bin/quicklaunch python3 - "${outs[@]}" <<'PY' || bad=1
import os, subprocess, sys
ql = os.environ["QL"]
names = [l.split()[0] for l in subprocess.run([ql, "secrets", "list"], capture_output=True, text=True).stdout.splitlines()[1:] if l.strip()]
vals = []
for n in names:
    v = subprocess.run([ql, "secrets", "get", n], capture_output=True).stdout
    if len(v) >= 12:
        vals.append((n, v))
files = [f for f in subprocess.run(["git", "ls-files", "-co", "--exclude-standard"], capture_output=True, text=True).stdout.split("\n") if f]
for d in sys.argv[1:]:
    for r, _, ns in os.walk(d):
        files += [os.path.join(r, n) for n in ns]
hit = False
for f in files:
    if not os.path.isfile(f) or os.path.islink(f):
        continue
    with open(f, "rb") as fh:
        data = fh.read()
    for n, v in vals:
        if v in data:
            print("stored secret %s found in %s" % (n, f)); hit = True
    data = None
print("store-value scan: %d secret(s) checked in %d file(s) (source + build outputs)" % (len(vals), len(files)))
vals = None
sys.exit(1 if hit else 0)
PY
fi
[ $bad = 0 ] && echo "secret scan clean ($(echo "$files" | wc -l) source files; build outputs: ${outs[*]:-none})"
exit $bad
