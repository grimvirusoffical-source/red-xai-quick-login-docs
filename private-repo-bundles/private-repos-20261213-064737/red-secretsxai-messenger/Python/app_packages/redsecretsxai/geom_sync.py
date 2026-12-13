# Visual carrier: geometry sync helpers (package-local).
"""keyed pilots for scale/rotation + orientation bits.

seed = K_vis (same bytes on encode/decode). Orientation bits are for SYNC
only; they never carry payload. The orientation code is a keyed 3-bit value
repeated across ``n`` pilot modules so the decoder can detect 0/90/180/270
rotation (and gross mirror via pattern mismatch).

API: orientation_pilots, estimate_orientation, apply_orientation,
scale_rotation_search, DEFAULTS_GEOM.
"""
from __future__ import annotations

import os
import sys
from typing import Optional

import numpy as np

_HERE = os.path.dirname(os.path.abspath(__file__))
if _HERE not in sys.path:
    sys.path.insert(0, _HERE)

import decode_math as _dm  # noqa: E402
from decode_math import Grid, HDR_MODULES, default_prng  # noqa: E402

try:
    import stencil_decode as _sd  # noqa: E402
    _HAVE_SD = True
except Exception:  # pragma: no cover
    _sd = None
    _HAVE_SD = False

__all__ = ["orientation_pilots", "estimate_orientation", "apply_orientation",
           "scale_rotation_search", "orientation_scores",
           "stamp_orientation", "DEFAULTS_GEOM"]

DEFAULTS_GEOM = {
    "n_orient_pilots": 8,
    "scales": (0.95, 1.0, 1.05),
    "angles": (0, 90, 180, 270),
    "n_marks": 16,
}

_ANGLES = (0, 90, 180, 270)


def orientation_pilots(seed: bytes, rows: int, cols: int, n: int = 8,
                       *, label: bytes = b"rsx orient") -> dict:
    """Keyed orientation-pilot module indices + expected ±1 pattern.

    Returns dict:
      - ``indices``: int32 (n,) module indices in the non-header region.
      - ``code``: the keyed 3-bit orientation code (int, 0..7).
      - ``expected_pattern``: float32 (n,) of ±1 = the 3-bit code bits tiled.
      - ``bits``: the 3 code bits (uint8).
    Deterministic from seed (K_vis).
    """
    N = int(rows) * int(cols)
    if N <= HDR_MODULES:
        raise ValueError("grid too small for HDR_MODULES")
    n = int(n)
    if n < 1:
        raise ValueError("n must be >= 1")
    nd = N - HDR_MODULES
    if n > nd:
        raise ValueError("n exceeds non-header modules")
    keys = np.frombuffer(default_prng(seed, label + b" perm", 4 * nd).tobytes(),
                         dtype="<u4")
    order = np.argsort(keys, kind="stable") + HDR_MODULES
    indices = order[:n].astype(np.int32)
    code = int(default_prng(seed, label + b" code", 1)[0] & 0x7)
    bits = np.array([(code >> 2) & 1, (code >> 1) & 1, code & 1], dtype=np.uint8)
    tiled = np.resize(bits, n).astype(np.uint8)
    # Keyed position mask keeps expected_pattern mixed even for code 0/7
    # (all-0 / all-1). Decoder knows the same mask from K_vis.
    mask = default_prng(seed, label + b" mask", n).astype(np.uint8) & 1
    patterned = tiled ^ mask
    expected = (2.0 * patterned.astype(np.float32) - 1.0).astype(np.float32)
    return {"indices": indices, "code": code, "bits": bits, "mask": mask,
            "expected_pattern": expected}


def _bipolar(levels: np.ndarray) -> np.ndarray:
    """Sign after mean-centering; constant inputs stay as sign(mean)."""
    x = np.asarray(levels, dtype=np.float64).reshape(-1)
    if x.size == 0:
        return x
    xc = x - x.mean()
    if float(np.linalg.norm(xc)) < 1e-12:
        return np.full_like(x, np.sign(x.mean()) or 1.0)
    return np.sign(xc)


def estimate_orientation(observed: np.ndarray, expected: np.ndarray) -> dict:
    """Pick the rotation whose pilot samples best match ``expected``.

    ``observed`` is either shape (4, n) — pilot levels sampled after undoing
    each candidate correction 0/90/180/270 (see orientation_scores) — or
    shape (n,) for a single candidate (returns angle 0 with its confidence).
    Soft Pearson correlation (mean-centred); constant expected patterns use
    ``tanh(mean(obs)*sign(e))``. Returns
    ``{"angle_deg", "confidence", "scores"}``. confidence in [0,1] folds in
    the margin over the runner-up. The angle is the CORRECTION to apply via
    apply_orientation.
    """
    e = np.asarray(expected, dtype=np.float64).reshape(-1)
    obs = np.asarray(observed, dtype=np.float64)
    if obs.ndim == 1:
        obs = obs[None, :]
    k = obs.shape[0]
    scores = np.full(k, -1.0)
    e_c = e - e.mean()
    e_norm = float(np.linalg.norm(e_c))
    for i in range(k):  # public loop (4 candidates)
        row = obs[i]
        if not np.all(np.isfinite(row)) or row.size != e.size:
            continue
        if e_norm < 1e-12:
            scores[i] = float(np.tanh(row.mean() * (np.sign(e[0]) or 1.0)))
        else:
            o_c = row - row.mean()
            den = float(np.linalg.norm(o_c) * e_norm) or 1.0
            scores[i] = float(np.dot(o_c, e_c) / den)
    bi = int(np.argmax(scores))
    srt = np.sort(scores)[::-1]
    best = float(srt[0])
    if k > 1:
        margin = max(0.0, (srt[0] - srt[1]) / 2.0)
        conf = float(np.clip(best, 0, 1) * np.clip(0.5 + margin, 0, 1))
    else:
        conf = float(np.clip(best, 0, 1))
    return {"angle_deg": (_ANGLES[bi] if k == 4 else 0), "confidence": conf,
            "scores": {(_ANGLES[i] if k == 4 else i): float(scores[i]) for i in range(k)}}


def orientation_scores(img: np.ndarray, grid: Grid, pilots: dict, *,
                       sigma: Optional[float] = None, mode: str = "centre") -> np.ndarray:
    """(4, n) pilot levels after applying each correction 0/90/180/270.

    Samples the FULL grid (CT-friendly) for each candidate, then gathers the
    pilot indices. Candidates whose rotated image doesn't fit the grid are
    NaN rows (estimate_orientation scores them -1).
    """
    idx = np.asarray(pilots["indices"], dtype=np.int64)
    out = np.full((4, idx.size), np.nan, dtype=np.float64)
    f = _gray(img)
    for i, a in enumerate(_ANGLES):
        r = apply_orientation(f, a)
        try:
            lv = _dm.sample_modules(r, grid, sigma=sigma, mode=mode)
        except ValueError:
            continue
        out[i] = lv[idx]
    return out


def stamp_orientation(field: np.ndarray, grid: Grid, pilots: dict, amp: float) -> np.ndarray:
    """Encode-side helper: add ±amp to the orientation-pilot modules of a float field."""
    f = np.asarray(field, dtype=np.float32).copy()
    m = grid.module_px
    oy, ox = int(round(grid.origin_y)), int(round(grid.origin_x))
    for i, s in zip(np.asarray(pilots["indices"]), pilots["expected_pattern"]):
        r, c = divmod(int(i), grid.cols)
        f[oy + r * m:oy + (r + 1) * m, ox + c * m:ox + (c + 1) * m] += float(amp) * float(s)
    return f


def apply_orientation(img: np.ndarray, angle_deg: int) -> np.ndarray:
    """Rotate by a multiple of 90° using np.rot90 (lossless)."""
    a = int(angle_deg) % 360
    if a not in _ANGLES:
        raise ValueError("angle_deg must be a multiple of 90")
    return np.rot90(np.asarray(img), k=(a // 90)) if a else np.asarray(img)


def _resize_bilinear(f: np.ndarray, factor: float) -> np.ndarray:
    """Resize a 2-D float image by ``factor`` (bilinear, edge-clamped)."""
    h, w = f.shape
    H, W = max(1, int(round(h * factor))), max(1, int(round(w * factor)))
    ys = np.clip((np.arange(H) + 0.5) / factor - 0.5, 0, h - 1)
    xs = np.clip((np.arange(W) + 0.5) / factor - 0.5, 0, w - 1)
    y0 = np.floor(ys).astype(int); x0 = np.floor(xs).astype(int)
    y1 = np.minimum(y0 + 1, h - 1); x1 = np.minimum(x0 + 1, w - 1)
    wy = (ys - y0)[:, None]; wx = (xs - x0)[None, :]
    a = f[y0][:, x0]; b = f[y0][:, x1]; c = f[y1][:, x0]; d = f[y1][:, x1]
    return ((a * (1 - wx) + b * wx) * (1 - wy) + (c * (1 - wx) + d * wx) * wy).astype(np.float32)


def _gray(img: np.ndarray) -> np.ndarray:
    f = np.asarray(img, dtype=np.float32)
    if f.ndim == 3:
        return f[..., 0] if f.shape[2] >= 1 else f.mean(axis=2)
    return f


def scale_rotation_search(img: np.ndarray, module_px_guess: int, rows: int, cols: int,
                          seed: bytes, *, scales=(0.95, 1.0, 1.05),
                          angles=(0, 90, 180, 270), sigma: float = 0.9,
                          n_marks: int = 16, search_px: float = 2.0,
                          step: float = 0.5) -> dict:
    """Grid search over {scale} x {angle}; correlate the keyed red-X skeleton.

    ``scales`` are hypotheses for observed/true size: each candidate image is
    resampled by 1/scale back to the nominal module pitch. ``best_angle`` is
    the CORRECTION angle (apply_orientation(img, best_angle) restores).

    Uses stencil_decode.skeleton_points(K_vis, ...) + locate_with_skeleton
    when available (falls back to a coarse energy peak otherwise). For each
    (scale, angle) the image is rotated via np.rot90 and resized by nearest
    sampling, then scored. Returns best scale/angle/origin/score.
    seed must be K_vis.
    """
    f = _gray(img)
    best = {"best_scale": 1.0, "best_angle": 0, "origin": (0.0, 0.0), "score": -1e30}
    if _HAVE_SD:
        try:
            sk = _sd.skeleton_points(seed, rows, cols, n_marks=n_marks)
        except Exception:
            sk = (np.zeros(0, np.int64), np.zeros(0, np.int64))
    else:
        sk = (np.zeros(0, np.int64), np.zeros(0, np.int64))

    for ang in angles:
        rot = np.rot90(f, k=(int(ang) % 360) // 90)
        for sc in scales:
            m = int(module_px_guess)
            rs = rot if abs(sc - 1.0) < 1e-9 else _resize_bilinear(rot, 1.0 / float(sc))
            if _HAVE_SD:
                res = _sd.locate_with_skeleton(rs, m, rows, cols, sk, float(sigma),
                                               search_px=search_px, step=step)
            else:  # pragma: no cover
                res = {"origin_y": 0.0, "origin_x": 0.0,
                       "score": float(np.mean(np.abs(rot)))}
            if res["score"] > best["score"]:
                best = {"best_scale": float(sc), "best_angle": int(ang) % 360,
                        "origin": (float(res["origin_y"]), float(res["origin_x"])),
                        "score": float(res["score"]), "module_px": m}
    return best
