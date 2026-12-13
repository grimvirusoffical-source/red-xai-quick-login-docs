# Visual carrier: stencil decode helpers (package-local).
"""zero-mean signed micro-digit stencils + matched-filter decode.

Each data module carries a small digit-glyph stencil rendered as a ZERO-MEAN
signed pattern (strokes positive, background negative, mean ≈ 0, unit L2
energy), multiplied by amplitude A and polarity ±1. After the keyed baked
Gaussian blur the decoder correlates each module patch with the known BLURRED
stencil (matched filter) → one soft score per module → hard bits + confidence
→ low-confidence modules become RS byte erasures.

API
---
make_stencils(module_px, digits=10, strokes=2, *, use_atlas=None)
    -> (D, S, m, m) float32, each mean≈0, unit L2. Uses glyphs.build_atlas when
    Pillow is available (use_atlas=True/None); pure-numpy seven-segment fallback
    otherwise (use_atlas=False forces the fallback).
blur_stencils(stencils, sigma) -> same shape
matched_score(patch, template, mode="amplitude"|"raw"|"normalized") -> float
    raw        = sum(p*t)                       (unnormalized MF)
    amplitude  = sum(p*t) / sum(t*t)            (≈ A·polarity; DEFAULT)
    normalized = sum(p*t) / (|p|·|t|+eps)       (in [-1, 1])
score_modules(img, grid, templates, digit_of_module, stroke_of_module,
              polarity_of_module=None, sigma=None, mode="amplitude") -> (N,)
soft_to_bits(scores, n_levels=2, *, thresholds=None)
    -> dict levels (int), confidence (float 0..1), erasure_mask (bool)
confidence_to_erasures(confidence, bits_per_module, *, thresh=0.3,
    missing=None) -> sorted unique byte-offset int array
skeleton_points(seed, rows, cols, n_marks=16) -> (y_mod, x_mod)
    Re-exports look.skeleton_points when importable; local deterministic
    fallback otherwise. seed MUST be K_vis (not the public header seed).
locate_with_skeleton(img, module_px, rows, cols, skeleton_yx, sigma,
    search_px=2.0, step=0.5) -> {origin_y, origin_x, score}
DEFAULTS_A1 — recommended knobs (module=5, sigma=0.9, bits=1, erase=0.3).
"""
from __future__ import annotations

import hashlib
import os
import sys
from typing import Optional, Tuple

import numpy as np

_HERE = os.path.dirname(os.path.abspath(__file__))
if _HERE not in sys.path:
    sys.path.insert(0, _HERE)

from decode_math import Grid, blur  # noqa: E402

__all__ = [
    "make_stencils", "blur_stencils", "matched_score", "score_modules",
    "soft_to_bits", "confidence_to_erasures", "skeleton_points",
    "red_x_template", "locate_with_skeleton", "DEFAULTS_A1",
]

DEFAULTS_A1 = {
    "module_px": 5,
    "sigma": 0.9,
    "bits": 1,                 # bipolar polarity is the primary channel in this mode
    "n_levels": 2,
    "A": 4.0,                  # amplitude(module=5, n_levels=2)
    "digits": 10,
    "strokes": 2,
    "score_mode": "amplitude", # unnormalized MF / ||t||^2 → recovers A·polarity
    "erase_thresh": 0.3,
    "erase_thresh_ladder": (0.15, 0.3),
    "n_marks": 16,
    "search_px": 2.0,
    "search_step": 0.5,
}


# ---------------------------------------------------------------------------
# Stencil bank
# ---------------------------------------------------------------------------
_SEG = {
    0: "abcdef", 1: "bc", 2: "abged", 3: "abgcd", 4: "fgbc",
    5: "afgcd", 6: "afgedc", 7: "abc", 8: "abcdefg", 9: "abcdfg",
}


def _seven_seg(digit: int, m: int, stroke: int) -> np.ndarray:
    """Pure-numpy 7-seg glyph on an m×m canvas in [0, 1] (no Pillow)."""
    S = max(16, 4 * m)
    big = np.zeros((S, S), dtype=np.float32)
    t = max(1, S // 10) * (1 + int(stroke))
    left, right = S // 5, S - S // 5
    top, mid, btm = S // 8, S // 2, S - S // 8
    for s in _SEG[int(digit) % 10]:
        if s == "a":
            big[top:top + t, left:right] = 1.0
        elif s == "g":
            big[mid - t // 2:mid - t // 2 + t, left:right] = 1.0
        elif s == "d":
            big[btm - t:btm, left:right] = 1.0
        elif s == "f":
            big[top:mid, left:left + t] = 1.0
        elif s == "e":
            big[mid:btm, left:left + t] = 1.0
        elif s == "b":
            big[top:mid, right - t:right] = 1.0
        elif s == "c":
            big[mid:btm, right - t:right] = 1.0
    # Box-downsample to m×m
    ys = np.linspace(0, S, m + 1).astype(int)
    xs = np.linspace(0, S, m + 1).astype(int)
    out = np.empty((m, m), dtype=np.float32)
    for i in range(m):
        for j in range(m):
            out[i, j] = big[ys[i]:ys[i + 1], xs[j]:xs[j + 1]].mean()
    return out


def _zero_mean_unit(g: np.ndarray) -> np.ndarray:
    s = np.asarray(g, dtype=np.float32)
    s = s - float(s.mean())
    nrm = float(np.sqrt((s * s).sum()))
    if nrm < 1e-12:
        # Degenerate (flat) glyph — put a tiny signed impulse so energy ≠ 0.
        s = np.zeros_like(s)
        s[0, 0] = 1.0
        s[-1, -1] = -1.0
        s = s - float(s.mean())
        nrm = float(np.sqrt((s * s).sum()))
    return (s / nrm).astype(np.float32)


def make_stencils(
    module_px: int,
    digits: int = 10,
    strokes: int = 2,
    *,
    use_atlas: Optional[bool] = None,
) -> np.ndarray:
    """Build a bank of zero-mean signed digit stencils.

    Returns shape ``(digits, strokes, m, m)`` float32. Each stencil has
    mean ≈ 0 and roughly unit L2 energy (sum of squares ≈ 1).
    """
    m = int(module_px)
    D, S = int(digits), int(strokes)
    if m < 3 or D < 1 or S < 1:
        raise ValueError("module_px>=3, digits>=1, strokes>=1 required")

    atlas = None
    if use_atlas is not False:
        try:
            from glyphs import build_atlas  # type: ignore
            # build_atlas -> (10, levels, strokes, h, w) in [0,1]
            # Take level = last (brightest) so strokes have max contrast.
            full = build_atlas(m, levels=4, strokes=S)
            atlas = full[:D, -1, :S]  # (D, S, m, m)
        except Exception:
            atlas = None
            if use_atlas is True:
                raise

    out = np.empty((D, S, m, m), dtype=np.float32)
    for d in range(D):
        for s in range(S):
            if atlas is not None:
                g = atlas[d, s]
            else:
                g = _seven_seg(d, m, s)
            out[d, s] = _zero_mean_unit(g)
    return out


def blur_stencils(stencils: np.ndarray, sigma: float) -> np.ndarray:
    """Blur every stencil with decode_math.blur (padded canvas, cropped back).

    Returns the same shape. Does NOT re-normalise — energy drops with σ, which
    is what the amplitude-mode matched filter expects.
    """
    st = np.asarray(stencils, dtype=np.float32)
    if st.ndim != 4:
        raise ValueError("stencils must be (D,S,m,m)")
    D, S, m, _ = st.shape
    # Pad so the blur of an isolated stencil doesn't wrap / reflect across
    # itself; crop the centre m×m afterwards.
    pad = max(2, int(np.ceil(3.0 * float(sigma))))
    out = np.empty_like(st)
    for d in range(D):
        for s in range(S):
            canvas = np.zeros((m + 2 * pad, m + 2 * pad), dtype=np.float32)
            canvas[pad:pad + m, pad:pad + m] = st[d, s]
            blurred = blur(canvas, sigma)
            out[d, s] = blurred[pad:pad + m, pad:pad + m]
    return out


# ---------------------------------------------------------------------------
# Matched filter
# ---------------------------------------------------------------------------
def matched_score(
    patch: np.ndarray,
    template: np.ndarray,
    mode: str = "amplitude",
) -> float:
    """Correlate one m×m patch against one m×m template.

    mode:
      * ``\"raw\"``         — Σ p·t  (unnormalized matched filter)
      * ``\"amplitude\"``   — Σ p·t / Σ t·t  (≈ A·polarity; DEFAULT)
      * ``\"normalized\"``  — Σ p·t / (|p|·|t|+ε)  ∈ [-1, 1]
    """
    p = np.asarray(patch, dtype=np.float64).ravel()
    t = np.asarray(template, dtype=np.float64).ravel()
    if p.shape != t.shape:
        raise ValueError("patch and template must have the same shape")
    dot = float(np.dot(p, t))
    if mode == "raw":
        return dot
    if mode == "amplitude":
        denom = float(np.dot(t, t))
        return dot / denom if denom > 1e-18 else 0.0
    if mode == "normalized":
        pn = float(np.sqrt(np.dot(p, p)))
        tn = float(np.sqrt(np.dot(t, t)))
        return dot / (pn * tn + 1e-18)
    raise ValueError("mode must be 'raw', 'amplitude', or 'normalized'")


def score_modules(
    img: np.ndarray,
    grid: Grid,
    templates: np.ndarray,
    digit_of_module: np.ndarray,
    stroke_of_module: np.ndarray,
    polarity_of_module: Optional[np.ndarray] = None,
    sigma: Optional[float] = None,
    mode: str = "amplitude",
) -> np.ndarray:
    """Matched-filter score every module in ``grid``.

    ``templates`` is (D, S, m, m). Pass pre-blurred templates (via
    ``blur_stencils``) for correct matched filtering under the baked σ;
    if ``sigma`` is given, raw templates are blurred here instead.
    ``digit_of_module`` / ``stroke_of_module`` are int arrays of length N.
    ``polarity_of_module`` (optional ±1) is multiplied out so a correctly
    keyed module scores ≈ +A (amplitude mode).
    """
    f = np.asarray(img, dtype=np.float32)
    if f.ndim != 2:
        raise ValueError("img must be 2-D")
    tmpl = np.asarray(templates, dtype=np.float32)
    if tmpl.ndim != 4:
        raise ValueError("templates must be (D,S,m,m)")
    if sigma is not None:
        tmpl = blur_stencils(tmpl, float(sigma))
    m = grid.module_px
    if tmpl.shape[2] != m or tmpl.shape[3] != m:
        raise ValueError("template size must equal grid.module_px")
    D, S = tmpl.shape[0], tmpl.shape[1]
    digits = np.asarray(digit_of_module, dtype=np.int64)
    strokes = np.asarray(stroke_of_module, dtype=np.int64)
    N = grid.n_modules
    if digits.shape != (N,) or strokes.shape != (N,):
        raise ValueError("digit/stroke arrays must have length n_modules")
    if polarity_of_module is None:
        pol = np.ones(N, dtype=np.float32)
    else:
        pol = np.asarray(polarity_of_module, dtype=np.float32)
        if pol.shape != (N,):
            raise ValueError("polarity_of_module must have length n_modules")

    oy, ox = float(grid.origin_y), float(grid.origin_x)
    rows, cols = grid.rows, grid.cols
    scores = np.empty(N, dtype=np.float32)
    for i in range(N):
        r, c = divmod(i, cols)
        y0 = int(round(oy + r * m))
        x0 = int(round(ox + c * m))
        patch = f[y0:y0 + m, x0:x0 + m]
        if patch.shape != (m, m):
            scores[i] = 0.0
            continue
        d = int(digits[i]) % D
        s = int(strokes[i]) % S
        scores[i] = float(pol[i]) * matched_score(patch, tmpl[d, s], mode=mode)
    return scores


# ---------------------------------------------------------------------------
# Soft → hard + erasures
# ---------------------------------------------------------------------------
def soft_to_bits(
    scores: np.ndarray,
    n_levels: int = 2,
    *,
    thresholds: Optional[np.ndarray] = None,
) -> dict:
    """Map soft scores to hard levels + confidence + erasure mask.

    For bipolar 1-bit (n_levels=2): level = (score > 0), confidence =
    clip(|score| / median(|score|), 0, 1) (or 1.0 if the median is 0).
    For multi-level: treat score magnitude bins via ``thresholds`` (length
    n_levels-1) or equal-width bins over [0, max|score|].
    ``erasure_mask`` is True where confidence < 0.3 (DEFAULTS_A1 erase_thresh);
    callers should usually recompute with confidence_to_erasures.
    """
    s = np.asarray(scores, dtype=np.float64)
    L = int(n_levels)
    if L < 2:
        raise ValueError("n_levels must be >= 2")
    abs_s = np.abs(s)
    med = float(np.median(abs_s)) if s.size else 0.0
    if med < 1e-12:
        conf = np.ones(s.shape, dtype=np.float32) if s.size else np.zeros(0, np.float32)
    else:
        conf = np.clip(abs_s / med, 0.0, 1.0).astype(np.float32)

    if L == 2:
        levels = (s > 0).astype(np.int32)
    else:
        if thresholds is None:
            hi = float(abs_s.max()) if s.size else 1.0
            if hi < 1e-12:
                hi = 1.0
            # Equal-width bins of |score|; sign still maps to high/low half.
            # Here the primary path is L=2; multi-level is a convenience.
            edges = np.linspace(0.0, hi, L // 2 + 1)[1:-1]
        else:
            edges = np.asarray(thresholds, dtype=np.float64)
        mag_idx = np.digitize(abs_s, edges)  # 0 .. L//2-1-ish
        # Map (sign, mag) → 0..L-1: negative = low half, positive = high half.
        half = L // 2
        levels = np.where(s >= 0, half + np.minimum(mag_idx, half - 1),
                          half - 1 - np.minimum(mag_idx, half - 1))
        levels = np.clip(levels, 0, L - 1).astype(np.int32)

    erase = conf < float(DEFAULTS_A1["erase_thresh"])
    return {
        "levels": levels,
        "confidence": conf,
        "erasure_mask": erase.astype(bool),
    }


def confidence_to_erasures(
    confidence: np.ndarray,
    bits_per_module: int,
    *,
    thresh: float = 0.3,
    missing: Optional[np.ndarray] = None,
) -> np.ndarray:
    """Map low-confidence (and optional missing) modules → RS byte offsets.

    Matches the ``erasures`` helper in ``_image.py``: for each marked module
    index i, emit byte offsets ``(i*bits + b) // 8`` for b in 0..bits-1, then
    unique-sort. Compatible with ``rs_ecc.decode(..., erasures=)`` and
    ``rs.decode_interleaved(..., erasures=)``.
    """
    conf = np.asarray(confidence, dtype=np.float64)
    bits = int(bits_per_module)
    if bits < 1:
        raise ValueError("bits_per_module must be >= 1")
    mask = conf < float(thresh)
    if missing is not None:
        mask = mask | np.asarray(missing, dtype=bool)
    idx = np.nonzero(mask)[0]
    if idx.size == 0:
        return np.zeros(0, dtype=np.int64)
    bitpos = idx[:, None] * bits + np.arange(bits, dtype=np.int64)[None, :]
    return np.unique((bitpos // 8).ravel()).astype(np.int64)


# ---------------------------------------------------------------------------
# sync: sparse red-X skeleton
# ---------------------------------------------------------------------------
def _fallback_skeleton_points(
    seed: bytes,
    rows: int,
    cols: int,
    n_marks: int = 16,
) -> Tuple[np.ndarray, np.ndarray]:
    """Deterministic stub used when look.skeleton_points is not importable.

    Seed = K_vis. Marks are alignment-only (not data carriers). Distribution
    is a keyed pick of distinct module cells, biased slightly toward the
    border so a small search window still sees them under mild crop.
    """
    if not isinstance(seed, (bytes, bytearray)):
        raise TypeError("seed must be bytes (K_vis)")
    N = int(rows) * int(cols)
    n = min(int(n_marks), N)
    # ChaCha-like keystream via SHA-256 expand (no crypto dep in hot path).
    buf = b""
    counter = 0
    while len(buf) < N * 8:
        buf += hashlib.sha256(bytes(seed) + b"rsx skeleton v1" +
                              counter.to_bytes(4, "little")).digest()
        counter += 1
    keys = np.frombuffer(buf[: N * 8], dtype="<u8").astype(np.uint64).copy()
    # Mild border bias: subtract a constant from interior keys so border
    # cells sort earlier on average, then take the first n of the argsort.
    yy = np.arange(N) // int(cols)
    xx = np.arange(N) % int(cols)
    border = ((yy == 0) | (yy == rows - 1) | (xx == 0) | (xx == cols - 1))
    # Stable keyed order with border preference.
    order = np.lexsort((keys, (~border).astype(np.uint8)))
    pick = order[:n]
    return (pick // int(cols)).astype(np.int32), (pick % int(cols)).astype(np.int32)


def skeleton_points(
    seed: bytes,
    rows: int,
    cols: int,
    n_marks: int = 16,
) -> Tuple[np.ndarray, np.ndarray]:
    """Return (y_mod, x_mod) of the sparse red-X alignment marks.

    Tries ``look.skeleton_points`` first; falls back to the local stub.
    **seed must be K_vis**, not the public header seed.
    """
    try:
        from look import skeleton_points as _sp  # type: ignore
        return _sp(seed, rows, cols, n_marks=n_marks)
    except Exception:
        pass
    # Also try package-relative / sibling path if look.py lands later.
    try:
        import importlib.util
        lp = os.path.join(_HERE, "look.py")
        if os.path.isfile(lp):
            spec = importlib.util.spec_from_file_location("rsx_look_a3", lp)
            mod = importlib.util.module_from_spec(spec)
            assert spec.loader is not None
            spec.loader.exec_module(mod)
            return mod.skeleton_points(seed, rows, cols, n_marks=n_marks)
    except Exception:
        pass
    return _fallback_skeleton_points(seed, rows, cols, n_marks)


def red_x_template(m: int) -> np.ndarray:
    """Zero-mean signed m×m red-X template (unit energy) for sync correlation."""
    t = np.zeros((m, m), dtype=np.float32)
    for i in range(m):
        t[i, i] = 1.0
        t[i, m - 1 - i] = 1.0
    # Thicken slightly for m>=5 so the blur still leaves energy.
    if m >= 5:
        for i in range(m - 1):
            t[i, min(m - 1, i + 1)] = max(t[i, min(m - 1, i + 1)], 0.5)
            t[i, max(0, m - 2 - i)] = max(t[i, max(0, m - 2 - i)], 0.5)
    return _zero_mean_unit(t)


def locate_with_skeleton(
    img: np.ndarray,
    module_px: int,
    rows: int,
    cols: int,
    skeleton_yx: Tuple[np.ndarray, np.ndarray],
    sigma: float,
    search_px: float = 2.0,
    step: float = 0.5,
) -> dict:
    """Sub-pixel origin search by correlating a red-X template at skeleton cells.

    ``skeleton_yx`` is ``(y_mod, x_mod)`` from ``skeleton_points(K_vis, ...)``.
    If the skeleton is empty, falls back to a coarse energy-peak search over
    the same window. Returns ``{\"origin_y\", \"origin_x\", \"score\"}``.
    """
    f = np.asarray(img, dtype=np.float32)
    if f.ndim == 3:
        # Prefer red channel if RGB; else mean.
        f = f[..., 0] if f.shape[2] >= 1 else f.mean(axis=2)
    m = int(module_px)
    y_mod = np.asarray(skeleton_yx[0], dtype=np.int64).ravel()
    x_mod = np.asarray(skeleton_yx[1], dtype=np.int64).ravel()
    tmpl = blur_stencils(red_x_template(m)[None, None], float(sigma))[0, 0]
    deltas = np.arange(-float(search_px), float(search_px) + 1e-9, float(step))
    best = {"origin_y": 0.0, "origin_x": 0.0, "score": -1e30}

    if y_mod.size == 0:
        # Energy-peak fallback: score = mean |patch| over a coarse grid.
        for dy in deltas:
            for dx in deltas:
                # Sample a few interior modules.
                acc = 0.0
                n = 0
                for r in range(0, rows, max(1, rows // 4)):
                    for c in range(0, cols, max(1, cols // 4)):
                        y0 = int(round(dy + r * m))
                        x0 = int(round(dx + c * m))
                        patch = f[y0:y0 + m, x0:x0 + m]
                        if patch.shape == (m, m):
                            acc += float(np.mean(np.abs(patch)))
                            n += 1
                score = acc / max(n, 1)
                if score > best["score"]:
                    best = {"origin_y": float(dy), "origin_x": float(dx),
                            "score": score}
        return best

    for dy in deltas:
        for dx in deltas:
            acc = 0.0
            n = 0
            for ym, xm in zip(y_mod, x_mod):
                y0 = int(round(dy + int(ym) * m))
                x0 = int(round(dx + int(xm) * m))
                patch = f[y0:y0 + m, x0:x0 + m]
                if patch.shape != (m, m):
                    continue
                acc += matched_score(patch, tmpl, mode="raw")
                n += 1
            score = acc / max(n, 1)
            if score > best["score"]:
                best = {"origin_y": float(dy), "origin_x": float(dx),
                        "score": float(score)}
    return best
