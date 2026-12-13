# Visual carrier: pyramid helpers (package-local).
"""Red-SecretsXAI: multi-scale pyramid rendering (encode-side helpers).

Stamps glyph/level energy at multiple scales (0.5×, 1×, 2× of base module)
so mild resize still leaves recoverable structure.  The decoder owns final
weighting; this module exposes suggested weights + a soft residual map.

All keyed streams use K_vis via chaff.ks when available, else a local twin.
"""
from __future__ import annotations

import importlib.util
from pathlib import Path
from typing import Iterable, Optional, Sequence

import numpy as np
from PIL import Image

__all__ = [
    "DEFAULT_SCALES", "DEFAULT_WEIGHTS",
    "pyramid_scales", "render_pyramid_layer", "combine_pyramid",
    "soft_residual_map", "stamp_multiscale_glyphs",
]

DEFAULT_SCALES = (0.5, 1.0, 2.0)
# Suggested decoder fusion weights (sum=1). Prefer native scale.
DEFAULT_WEIGHTS = {0.5: 0.25, 1.0: 0.50, 2.0: 0.25}


def _load_chaff():
    p = Path(__file__).resolve().parent / "chaff.py"
    spec = importlib.util.spec_from_file_location("_rsx_chaff_pyr", p)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def _load_glyphs():
    p = Path(__file__).resolve().parent / "glyphs.py"
    spec = importlib.util.spec_from_file_location("_rsx_glyphs_pyr", p)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def pyramid_scales(base_module_px: int = 5) -> list[dict]:
    """Describe pyramid layers relative to ``base_module_px``.

    Returns list of dicts: ``{scale, module_px, weight, label}``.
    ``module_px`` is max(2, round(base * scale)).
    """
    base = int(base_module_px)
    out = []
    for s in DEFAULT_SCALES:
        m = max(2, int(round(base * float(s))))
        out.append({
            "scale": float(s),
            "module_px": m,
            "weight": float(DEFAULT_WEIGHTS.get(float(s), 1.0 / len(DEFAULT_SCALES))),
            "label": "half" if s < 1 else ("native" if s == 1 else "double"),
        })
    return out


def render_pyramid_layer(
    offsets: np.ndarray,
    *,
    side: int,
    module_px: int,
    scale: float = 1.0,
    base: float = 160.0,
    glyph_amp: float = 24.0,
    digits: Optional[np.ndarray] = None,
    strokes: Optional[np.ndarray] = None,
    kvis: Optional[bytes] = None,
    base_module_px: Optional[int] = None,
) -> np.ndarray:
    """Render one pyramid layer as float32 (H, W).

    ``offsets`` length N=side*side bipolar level offsets at the *logical* module
    grid.  Glyphs are stamped at ``module_px`` (the layer's module size), then
    Lanczos-resized to the **native** canvas ``(side * base_module_px)^2``.

    ``base_module_px`` defaults to ``round(module_px / scale)`` so callers using
    ``pyramid_scales()`` get a shared canvas.  Pass it explicitly when combining.

    When ``digits`` is None and ``kvis`` is set, chaff_layout supplies glyphs.
    """
    off = np.asarray(offsets, np.float32).reshape(-1)
    N = side * side
    if off.size != N:
        raise ValueError("offsets length must equal side*side")
    m = int(module_px)
    if base_module_px is not None:
        native_m = int(base_module_px)
    elif abs(float(scale) - 1.0) > 1e-9:
        native_m = max(2, int(round(m / float(scale))))
    else:
        native_m = m

    if digits is None:
        if kvis is None:
            digits = np.zeros(N, np.int32)
            strokes = np.zeros(N, np.int32)
            inten = np.full(N, 2, np.int32)
        else:
            chaff = _load_chaff()
            lay = chaff.chaff_layout(kvis, N)
            digits, strokes, inten = lay["digit"], lay["stroke"], lay["inten"]
    else:
        digits = np.asarray(digits, np.int32).reshape(-1)
        strokes = np.asarray(strokes if strokes is not None else np.zeros(N), np.int32).reshape(-1)
        inten = np.full(N, 2, np.int32)

    glyphs = _load_glyphs()
    g = min(m, 3 if m <= 4 else (4 if m <= 6 else 5))
    atlas = glyphs.build_atlas(g, 3, 2)  # (10,L,S,g,g)
    field = np.full((side * m, side * m), float(base), np.float32)
    for i in range(N):
        r, c = divmod(i, side)
        y0, x0 = r * m, c * m
        field[y0:y0 + m, x0:x0 + m] += float(off[i])
        d = int(digits[i]) % 10
        s = int(strokes[i]) % 2
        lv = int(inten[i]) % 3
        glyph = atlas[d, lv, s]
        o = (m - g) // 2
        field[y0 + o:y0 + o + g, x0 + o:x0 + o + g] += glyph * float(glyph_amp)

    target = side * native_m
    if field.shape[0] != target:
        im = Image.fromarray(field, mode="F").resize((target, target), Image.LANCZOS)
        field = np.asarray(im, np.float32)
    return field


def combine_pyramid(
    layers: Sequence[np.ndarray],
    weights: Optional[Sequence[float]] = None,
) -> np.ndarray:
    """Weighted sum of same-shaped float layers.  Weights renormalised to sum 1."""
    if not layers:
        raise ValueError("no layers")
    arrs = [np.asarray(L, np.float32) for L in layers]
    shape = arrs[0].shape
    for a in arrs:
        if a.shape != shape:
            raise ValueError("all layers must share shape")
    if weights is None:
        w = np.full(len(arrs), 1.0 / len(arrs), np.float64)
    else:
        w = np.asarray(weights, np.float64).reshape(-1)
        if w.size != len(arrs):
            raise ValueError("weights length mismatch")
        s = float(w.sum())
        if s <= 0:
            raise ValueError("weights must sum > 0")
        w = w / s
    out = np.zeros(shape, np.float32)
    for a, wi in zip(arrs, w):
        out += np.float32(wi) * a
    return out


def soft_residual_map(
    observed: np.ndarray,
    predicted_native: np.ndarray,
    *,
    scales: Iterable[float] = DEFAULT_SCALES,
) -> dict:
    """Encode-side / offline helper: per-scale residual energy after predicting
    the native layer.  Decoder may use inverse residual as fusion confidence.

    Returns ``{scale: mean_abs_residual}`` after resizing ``observed`` to each
    scale's implied resolution relative to predicted_native.
    """
    obs = np.asarray(observed, np.float32)
    pred = np.asarray(predicted_native, np.float32)
    if obs.shape != pred.shape:
        raise ValueError("observed/predicted shape mismatch")
    H, W = pred.shape
    out = {}
    for s in scales:
        s = float(s)
        if abs(s - 1.0) < 1e-9:
            r = obs - pred
        else:
            th, tw = max(2, int(round(H * s))), max(2, int(round(W * s)))
            o_s = np.asarray(Image.fromarray(obs, mode="F").resize((tw, th), Image.LANCZOS), np.float32)
            p_s = np.asarray(Image.fromarray(pred, mode="F").resize((tw, th), Image.LANCZOS), np.float32)
            r = o_s - p_s
        out[s] = float(np.mean(np.abs(r)))
    return out


def stamp_multiscale_glyphs(
    canvas: np.ndarray,
    digits: np.ndarray,
    *,
    side: int,
    base_module_px: int,
    scales: Sequence[float] = DEFAULT_SCALES,
    amp: float = 20.0,
) -> np.ndarray:
    """Add glyph energy at each pyramid scale onto a float canvas (copy).

    Canvas must be ``(side*base_module_px,)^2``.  Half-scale stamps coarser
    glyphs; double-scale stamps finer glyphs into each module quadrant group.
    """
    out = np.array(canvas, np.float32, copy=True)
    glyphs = _load_glyphs()
    m0 = int(base_module_px)
    digits = np.asarray(digits, np.int32).reshape(-1)
    N = side * side
    for s in scales:
        s = float(s)
        m = max(2, int(round(m0 * s)))
        g = min(m, 3 if m <= 4 else (4 if m <= 6 else 5))
        atlas = glyphs.build_atlas(g, 1, 1)[:, 0, 0]  # (10,g,g)
        if abs(s - 1.0) < 1e-9:
            for i in range(N):
                r, c = divmod(i, side)
                y0, x0 = r * m0 + (m0 - g) // 2, c * m0 + (m0 - g) // 2
                out[y0:y0 + g, x0:x0 + g] += atlas[int(digits[i]) % 10] * amp
        elif s < 1.0:
            # Coarser: one glyph covering 2x2 native modules (approx).
            step = max(1, int(round(1.0 / s)))
            for r in range(0, side, step):
                for c in range(0, side, step):
                    i = r * side + c
                    y0 = r * m0 + (step * m0 - g) // 2
                    x0 = c * m0 + (step * m0 - g) // 2
                    if y0 < 0 or x0 < 0:
                        continue
                    if y0 + g > out.shape[0] or x0 + g > out.shape[1]:
                        continue
                    out[y0:y0 + g, x0:x0 + g] += atlas[int(digits[i]) % 10] * (amp * 0.7)
        else:
            # Finer: stamp gxg at centre of each native module (same as native
            # but smaller footprint relative to energy — already covered by s=1).
            # Place an extra half-offset copy for sub-module energy.
            for i in range(N):
                r, c = divmod(i, side)
                y0 = r * m0 + (m0 - g) // 2
                x0 = c * m0 + (m0 - g) // 2
                out[y0:y0 + g, x0:x0 + g] += atlas[int(digits[i]) % 10] * (amp * 0.5)
    return out
