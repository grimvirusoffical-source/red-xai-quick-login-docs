#!/usr/bin/env python3
"""Lay downloaded librsx-<os>-<arch> artifacts into SDK per-platform folders."""
from __future__ import annotations
import argparse, shutil, sys
from pathlib import Path

# artifact name stem -> (natives_dir, npm_prebuild, nuget_rid, maven_os_arch, lib_names)
MAP = {
    "linux-x86_64": ("linux-x86_64", "linux-x64", "linux-x64", "linux-x86_64", ("librsx.so",)),
    "linux-aarch64": ("linux-aarch64", "linux-arm64", "linux-arm64", "linux-aarch64", ("librsx.so",)),
    "darwin-x86_64": ("darwin-x86_64", "darwin-x64", "osx-x64", "darwin-x86_64", ("librsx.dylib",)),
    "darwin-arm64": ("darwin-arm64", "darwin-arm64", "osx-arm64", "darwin-arm64", ("librsx.dylib",)),
    "win-x86_64": ("win-x86_64", "win32-x64", "win-x64", "win-x86_64", ("librsx.dll", "rsx.dll")),
    "win-arm64": ("win-arm64", "win32-arm64", "win-arm64", "win-arm64", ("librsx.dll", "rsx.dll")),
}

def find_lib(src: Path, names: tuple[str, ...]) -> Path | None:
    for n in names:
        p = src / n
        if p.is_file():
            return p
    # also search one level deep
    for n in names:
        for p in src.rglob(n):
            if p.is_file():
                return p
    return None

def _atomic_copy(src, dst):
    """Copy to a temp file in the same dir, then rename over dst.
    Never truncate a shared library in place: processes that have it mmapped
    (ctypes CDLL in a running test suite) would SIGSEGV when the pages change."""
    import os, tempfile
    dst = str(dst)
    fd, tmp = tempfile.mkstemp(prefix=".tmp-", dir=os.path.dirname(dst))
    os.close(fd)
    try:
        shutil.copy2(src, tmp)
        os.replace(tmp, dst)
    except BaseException:
        try: os.unlink(tmp)
        except OSError: pass
        raise


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--artifacts", type=Path, required=True, help="Dir with librsx-<os>-<arch>/ subdirs or files")
    ap.add_argument("--repo", type=Path, default=Path("."))
    args = ap.parse_args()
    root = args.repo.resolve()
    art = args.artifacts.resolve()

    # Accept either flat files librsx-linux-x86_64/librsx.so or artifact dirs
    found = []
    for key, (nat, npm, rid, maven, names) in MAP.items():
        # look for artifact dir named librsx-<key> or <key>
        candidates = [
            art / f"librsx-{key}",
            art / key,
            art / f"librsx-{key.replace('-', '_')}",
        ]
        src_dir = next((c for c in candidates if c.is_dir()), None)
        if src_dir is None:
            # Flat files must be keyed (e.g. linux-x86_64-librsx.so); never match a bare
            # librsx.so via rglob of the whole artifacts tree (that steals siblings).
            lib = None
            for n in names:
                cand = art / f"{key}-{n}"
                if cand.is_file():
                    lib = cand
                    break
            if lib is None:
                print(f"NOT RUN: no native artifact for {key} (not built on this host)", file=sys.stderr)
                continue
            src_dir = lib.parent
            lib_path = lib
        else:
            lib_path = find_lib(src_dir, names)
        if not lib_path:
            print(f"NOT RUN: no library file in {src_dir} for {key}", file=sys.stderr)
            continue

        dests = [
            root / "natives" / nat / lib_path.name,
            root / "packages" / "npm" / "prebuilds" / npm / lib_path.name,
            root / "packages" / "nuget" / "RedXAI.Encrypt" / "runtimes" / rid / "native" / lib_path.name,
            root / "packages" / "maven" / "src" / "main" / "resources" / "native" / maven / lib_path.name,
            root / "redxai" / "_native" / nat / lib_path.name,
        ]
        # Host-primary copy into redxai/_native/ root for current CI host is handled separately
        for d in dests:
            d.parent.mkdir(parents=True, exist_ok=True)
            _atomic_copy(lib_path, d)
            print(f"OK {key}: {lib_path} -> {d}")
        found.append(key)

    if not found:
        print("ERROR: no artifacts laid out", file=sys.stderr)
        return 1
    print("Laid out:", ", ".join(found))
    return 0

if __name__ == "__main__":
    raise SystemExit(main())
