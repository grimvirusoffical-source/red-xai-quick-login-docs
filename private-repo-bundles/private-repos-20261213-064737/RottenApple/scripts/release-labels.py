#!/usr/bin/env python3
"""Release asset labels for Rotten Apple (filename -> GitHub display label).

  release-labels.py VERSION FILE...   prints "FILE<TAB>LABEL" for each file

Labels follow "<Product> [Beta ]<version> (<Platform>) — <Kind>". A version with a pre-release
suffix (0.1.0-beta.1) is shown as Beta. Files that do not match the map fail loudly.
"""
import re, sys

PRODUCT = "Rotten Apple"
# filename slug -> platform shown to users
PLATFORMS = {
    "mac-m1-arm64": "Mac, M1 chip", "mac-intel-x64": "Mac, Intel chip", "mac-universal": "Mac, Universal",
    "windows-x64": "Windows", "windows-arm64": "Windows, ARM",
    "linux-x64": "Linux", "linux-arm64": "Linux, ARM64",
    "browser-extension": "Browser extension", "chrome-extension": "Chrome extension",
    "opera-extension": "Opera extension", "firefox-extension": "Firefox extension", "edge-extension": "Edge extension",
}
KINDS = [(r"\.rarxai$", "Store package (.rarxai)"), (r"\.pkg$", "Installer (.pkg)"), (r"\.dmg$", "Disk image (.dmg)"),
         (r"\.deb$", "Debian package (.deb)"), (r"\.tar\.gz$", "Portable (.tar.gz)"), (r"\.xpi$", "Extension (.xpi)"),
         (r"\.zip$", "Portable (.zip)"), (r"\.exe$", "Installer (.exe)")]

def label(version, f):
    base = re.match(r"\d+\.\d+\.\d+", version).group(0)
    head = f"{PRODUCT} {'Beta ' if '-' in version else ''}{base}"
    if f in ("SHA256SUMS", "SHA256SUMS.txt"): return f"{head} — Checksums (SHA-256)"
    if f.endswith("TEST-ROOT.pub"): return f"{head} — Test root certificate"
    for slug, plat in PLATFORMS.items():
        if f"-{slug}" in f:
            if slug.endswith('extension'): return f"{head} ({plat})"
            kind = next(k for p, k in KINDS if re.search(p, f))
            return f"{head} ({plat}) — {kind}"
    raise SystemExit(f"release-labels: no label for {f}; add it to PLATFORMS")

if __name__ == "__main__":
    if sys.argv[1] == "--title":
        v = sys.argv[2]; m = re.match(r"(\d+\.\d+\.\d+)(?:-(\w+)\.?(\d+)?)?", v)
        extra = f" (RC {m.group(3)})" if m.group(2) == "rc" else (f" (beta {m.group(3)})" if m.group(3) and m.group(3) != "1" else "")
        print(f"{PRODUCT} {'Beta ' if m.group(2) else ''}{m.group(1)}{extra}"); sys.exit()
    v, files = sys.argv[1], sys.argv[2:]
    for f in files: print(f"{f}\t{label(v, f.split('/')[-1])}")
