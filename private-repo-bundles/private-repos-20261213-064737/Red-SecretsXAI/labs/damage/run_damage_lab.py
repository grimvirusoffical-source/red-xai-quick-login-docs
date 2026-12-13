#!/usr/bin/env python3
"""Seeded damage lab: resize/crop/blur/rotate/scratch on encoded PNGs; keep regressions."""
from __future__ import annotations
import argparse, json, hashlib, os, sys, tempfile
from pathlib import Path
import numpy as np
from PIL import Image, ImageFilter, ImageDraw

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
from redsecretsxai import _image as img
sys.path.insert(0, str(ROOT / "image-team"))
try:
    from damage_recover import decode_robust as _decode_robust
except ImportError:
    _decode_robust = None

REGRESSION = Path(__file__).parent / "regressions"
REGRESSION.mkdir(exist_ok=True)

def seed_rng(seed: int):
    rng = np.random.default_rng(seed)
    return rng

def png_to_rgb(path: Path):
    im = Image.open(path).convert("RGB")
    return im, np.asarray(im)

def save_rgb(arr: np.ndarray, path: Path):
    Image.fromarray(arr.astype(np.uint8), "RGB").save(path, format="PNG")

def damage_resize(im: Image.Image, rng, scale=None):
    if scale is None:
        scale = float(rng.uniform(0.85, 1.15))
    w, h = im.size
    nw, nh = max(8, int(w * scale)), max(8, int(h * scale))
    return im.resize((nw, nh), Image.Resampling.BICUBIC)

def damage_crop(im: Image.Image, rng, frac=None):
    if frac is None:
        frac = float(rng.uniform(0.02, 0.08))
    w, h = im.size
    dx, dy = int(w * frac), int(h * frac)
    return im.crop((dx, dy, w - dx, h - dy))

def damage_blur(im: Image.Image, rng, radius=None):
    if radius is None:
        radius = float(rng.uniform(0.5, 1.8))
    return im.filter(ImageFilter.GaussianBlur(radius=radius))

def damage_rotate(im: Image.Image, rng, deg=None):
    if deg is None:
        deg = float(rng.choice([-2, -1, 1, 2]))
    return im.rotate(deg, expand=True, fillcolor=(0, 0, 0))

def damage_scratch(im: Image.Image, rng, n_lines=None):
    if n_lines is None:
        n_lines = int(rng.integers(1, 4))
    out = im.copy()
    draw = ImageDraw.Draw(out)
    w, h = out.size
    for _ in range(n_lines):
        x0, y0 = int(rng.integers(0, w)), int(rng.integers(0, h))
        x1, y1 = int(rng.integers(0, w)), int(rng.integers(0, h))
        color = tuple(int(c) for c in rng.integers(0, 256, size=3))
        draw.line((x0, y0, x1, y1), fill=color, width=int(rng.integers(1, 3)))
    return out

DAMAGERS = {
    "resize": damage_resize,
    "crop": damage_crop,
    "blur": damage_blur,
    "rotate": damage_rotate,
    "scratch": damage_scratch,
}

def encode_probe(payload: bytes, module=6, noise=10) -> Path:
    td = Path(tempfile.mkdtemp(prefix="rsx_dmg_"))
    path = td / "clean.png"
    img.encode_image(payload, str(path), module=module, noise=noise, verify=True)
    return path

def run(seed: int = 20261019, keep_fail: bool = True, robust: bool = False):
    rng = seed_rng(seed)
    payload = b"RSX-PHASE-C-DAMAGE|" + hashlib.sha256(b"public-diag").digest()
    clean = encode_probe(payload)
    results = []
    for name, fn in DAMAGERS.items():
        im = Image.open(clean).convert("RGB")
        damaged = fn(im, rng)
        out = REGRESSION / ("seed%d_%s.png" % (seed, name))
        damaged.save(out)
        status = "decode_ok"
        detail = ""
        try:
            dec = _decode_robust if (robust and _decode_robust) else img.decode_image
            got = dec(str(out))
            if got != payload:
                status = "WRONG_PLAINTEXT"
                detail = "len=%d" % len(got)
        except Exception as e:
            status = "decode_fail"
            detail = "%s: %s" % (type(e).__name__, e)
            if not keep_fail:
                out.unlink(missing_ok=True)
        row = {"damage": name, "seed": seed, "path": str(out.name), "status": status, "detail": detail}
        results.append(row)
        print("%s\t%s\t%s" % (name, status, detail))
    summary = REGRESSION / ("summary_seed%d%s.json" % (seed, "_robust" if robust else ""))
    summary.write_text(json.dumps({"seed": seed, "payload_sha256": hashlib.sha256(payload).hexdigest(),
                                   "results": results}, indent=2))
    print("wrote", summary)
    return results

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--seed", type=int, default=20261019)
    ap.add_argument("--robust", action="store_true", help="decode via image-team/damage_recover")
    args = ap.parse_args()
    run(seed=args.seed, robust=args.robust)

if __name__ == "__main__":
    main()
