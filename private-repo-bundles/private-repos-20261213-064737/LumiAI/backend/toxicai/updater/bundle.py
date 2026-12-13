"""Build the Resources bundle published on a GitHub release.

The tarball is laid out like /Applications/LumiAI.app/Contents/Resources:
backend/ (includes the web UI), requirements.txt, cloud/, red-xai-hunt/,
and app.asar for the Electron shell. User data is not part of the bundle.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import re
import shutil
import subprocess
import sys
import tarfile
from pathlib import Path

ALLOWED = ("backend", "requirements.txt", "cloud", "red-xai-hunt", "app.asar")
SKIP_DESKTOP = {"node_modules", "vendor", "release", "package-lock.json"}


def read_version(src: Path) -> str:
    text = (src / "backend" / "toxicai" / "__init__.py").read_text("utf-8")
    match = re.search(r'__version__\s*=\s*["\']([^"\']+)["\']', text)
    if not match:
        raise SystemExit("backend/toxicai/__init__.py has no __version__")
    return match.group(1)


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def _ignore(directory, names):
    drop = {"__pycache__", ".DS_Store", ".pytest_cache"}
    return {name for name in names if name in drop or name.endswith((".pyc", ".egg-info"))}


def _pack_shell(desktop: Path, dest_asar: Path) -> None:
    stage = dest_asar.parent / "_electron_stage"
    if stage.exists():
        shutil.rmtree(stage)
    stage.mkdir(parents=True)
    for entry in desktop.iterdir():
        if entry.name in SKIP_DESKTOP or entry.name.startswith("."):
            continue
        target = stage / entry.name
        if entry.is_dir():
            shutil.copytree(entry, target, ignore=_ignore)
        elif entry.is_file():
            shutil.copy2(entry, target)
    subprocess.check_call(["npx", "--yes", "@electron/asar", "pack", str(stage), str(dest_asar)])
    shutil.rmtree(stage, ignore_errors=True)


def build_bundle(src: Path, out_dir: Path, *, version: str, notes: str, url: str, pack_shell: bool = False) -> dict:
    src, out_dir = Path(src), Path(out_dir)
    found = read_version(src)
    if found != version:
        raise SystemExit(f"tag version {version} does not match __version__ {found}. Bump backend/toxicai/__init__.py first.")
    if not (src / "backend" / "toxicai" / "web" / "index.html").is_file():
        raise SystemExit("backend/toxicai/web/index.html is missing; refusing to publish an incomplete bundle.")
    stage = out_dir / "_stage"
    if stage.exists():
        shutil.rmtree(stage)
    stage.mkdir(parents=True)
    shutil.copytree(src / "backend", stage / "backend", ignore=_ignore)
    req = src / "requirements.txt"
    if req.is_file():
        shutil.copy2(req, stage / "requirements.txt")
    cloud = src / "cloud"
    if cloud.is_dir():
        shutil.copytree(cloud, stage / "cloud", ignore=_ignore)
    hunt = src / "red-xai-hunt"
    if (hunt / "dist").is_dir() and (hunt / "package.json").is_file():
        dest = stage / "red-xai-hunt"
        dest.mkdir()
        shutil.copy2(hunt / "package.json", dest / "package.json")
        shutil.copytree(hunt / "dist", dest / "dist", ignore=_ignore)
    if pack_shell:
        desktop = src / "desktop"
        if not desktop.is_dir():
            raise SystemExit("desktop/ is missing, so the Electron shell cannot be packed.")
        _pack_shell(desktop, stage / "app.asar")
    out_dir.mkdir(parents=True, exist_ok=True)
    tar_name = f"LumiAI-{version}-resources.tar.gz"
    tar_path = out_dir / tar_name
    with tarfile.open(tar_path, "w:gz") as archive:
        for path in sorted(stage.rglob("*")):
            archive.add(path, arcname=path.relative_to(stage).as_posix(), recursive=False)
    digest = sha256_file(tar_path)
    (out_dir / f"{tar_name}.sha256").write_text(f"{digest}  {tar_name}\n", "utf-8")
    manifest = {"version": version, "url": url, "sha256": digest, "notes": notes}
    (out_dir / "lumi-update.json").write_text(json.dumps(manifest, indent=2) + "\n", "utf-8")
    shutil.rmtree(stage, ignore_errors=True)
    return manifest


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Build a Lumi update bundle and lumi-update.json")
    parser.add_argument("--src", default=".")
    parser.add_argument("--out", default="dist")
    parser.add_argument("--version", required=True)
    parser.add_argument("--url", required=True)
    parser.add_argument("--notes", default="")
    parser.add_argument("--notes-file", default="")
    parser.add_argument("--pack-shell", action="store_true")
    args = parser.parse_args(argv)
    notes = args.notes
    if args.notes_file:
        notes = Path(args.notes_file).read_text("utf-8")
    manifest = build_bundle(Path(args.src), Path(args.out), version=args.version, notes=notes,
                            url=args.url, pack_shell=args.pack_shell)
    missing = [key for key in ("version", "url", "sha256", "notes") if key not in manifest]
    if missing or len(manifest["sha256"]) != 64:
        raise SystemExit("manifest is incomplete")
    print(manifest["sha256"])
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
