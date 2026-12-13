#!/usr/bin/env python3
"""Fail if the public tree references image-team/, NOTES-*.md or docs/format.md (internal only)."""
from __future__ import annotations
import re, sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SKIP_PARTS = {".git", "stress", "__pycache__", "node_modules", "dist", "build", "image-team", "image_team",
              "bin", "obj", ".venv", "venv", "red_xai_encrypt.egg-info", ".pytest_cache",
              "labs", ".venv-pkg", ".venv-test", "core/build-rel-x64", "core/build-rel-aarch64",
              "core/build-rel-mingw", "core/build-nosan", "core/build-asan", "core/build-mingw",
              "core/build-aarch64", "internal", "core/build-fuzz", "core/build-image", "core/build"}
ALLOW_NAME = {".publishignore", "MANIFEST.in", "check_shipped_language.py",
              "check_public_tree.py", "test_shipped_language.py",
              "test_image_v2.py", "test_damage_recover.py", "test_public_terms.py", "a4_diff_harness.py",
              ".npmignore"}
RX_IMAGE = re.compile(r"image[_\-]?team", re.I)
RX_NOTES = re.compile(r"NOTES-")
RX_FORMAT = re.compile(r"format\.md")

def main() -> int:
    hits = []
    for p in ROOT.rglob("*"):
        if not p.is_file():
            continue
        if any(part in SKIP_PARTS for part in p.parts):
            continue
        if p.name in ALLOW_NAME:
            continue
        # Internal working notes themselves (publishignored)
        if p.name.startswith("NOTES-") or p.name.startswith("ROADMAP-") or p.name.startswith("REVIEW-"):
            continue
        if p.name in {"SPEC.md", "PROJECT-EXPLAINED.md", "NOTES.md"} or p.relative_to(ROOT).as_posix() == "docs/format.md":
            continue
        try:
            text = p.read_text(encoding="utf-8", errors="replace")
        except Exception:
            continue
        for i, line in enumerate(text.splitlines(), 1):
            low = line.lower()
            # image-team
            if RX_IMAGE.search(line):
                if "exclude" in low or "prune" in low:
                    continue
                if p.name.endswith("ignore") or p.name.endswith("Ignore"):
                    continue
                if low.strip().startswith("#") and ("never" in low or "publishignore" in low or "not ship" in low):
                    continue
                hits.append((p.relative_to(ROOT).as_posix(), i, line.strip()[:160], "image-team"))
            # NOTES- (internal note filenames must not be cited publicly)
            if RX_NOTES.search(line):
                if p.name.endswith("ignore") or p.name.endswith("Ignore"):
                    continue
                if "exclude" in low or "prune" in low:
                    continue
                hits.append((p.relative_to(ROOT).as_posix(), i, line.strip()[:160], "NOTES-"))
            # format.md is internal; public refs must point at docs/spec/
            if RX_FORMAT.search(line):
                if p.name.endswith("ignore") or p.name.endswith("Ignore") or p.name == "MANIFEST.in":
                    continue
                hits.append((p.relative_to(ROOT).as_posix(), i, line.strip()[:160], "format.md"))
    if hits:
        print("public-tree banned refs (%d):" % len(hits))
        for rel, i, s, kind in hits:
            print(f"  [{kind}] {rel}:{i}: {s}")
        return 1
    print("public-tree check: OK")
    return 0

if __name__ == "__main__":
    raise SystemExit(main())
