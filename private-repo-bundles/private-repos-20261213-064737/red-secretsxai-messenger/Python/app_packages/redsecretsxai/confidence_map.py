# Visual carrier: confidence map helpers (package-local).
"""per-module confidence map (diagnostics + RS erasures).

conf = slice_conf * score_conf, forced to 0 where ``missing``.
  * slice_conf: soft_slice distance-to-boundary confidence (or caller's
    ``soft_conf``), in [0,1].
  * score_conf: optional matched-filter |score| / median|score| clipped to
    [0,1] (same normalisation as stencil_decode.soft_to_bits).
Feeds RS via erasures_from_map -> stencil_decode.confidence_to_erasures.

Privacy: the map exposes per-module reliability only, never levels/bits,
so it is safe for the diagnostic report as long as you don't also export
the module permutation.

API: confidence_map, to_image, erasures_from_map, summarize, DEFAULTS_CONF.
"""
from __future__ import annotations

import os
import sys
from typing import Optional

import numpy as np

_HERE = os.path.dirname(os.path.abspath(__file__))
if _HERE not in sys.path:
    sys.path.insert(0, _HERE)

from decode_math import soft_slice  # noqa: E402

try:
    from stencil_decode import confidence_to_erasures as _c2e  # noqa: E402
except Exception:  # pragma: no cover
    def _c2e(confidence, bits_per_module, *, thresh=0.3, missing=None):
        conf = np.asarray(confidence, dtype=np.float64)
        mask = conf < float(thresh)
        if missing is not None:
            mask = mask | np.asarray(missing, dtype=bool)
        idx = np.nonzero(mask)[0]
        if idx.size == 0:
            return np.zeros(0, dtype=np.int64)
        bp = idx[:, None] * int(bits_per_module) + np.arange(int(bits_per_module))[None, :]
        return np.unique((bp // 8).ravel()).astype(np.int64)

__all__ = ["confidence_map", "to_image", "erasures_from_map", "summarize", "DEFAULTS_CONF"]

DEFAULTS_CONF = {"thresh": 0.3, "preview_scale": 4}


def confidence_map(levels_or_scores: np.ndarray, n_levels: int, *,
                   soft_conf: Optional[np.ndarray] = None,
                   scores: Optional[np.ndarray] = None,
                   missing: Optional[np.ndarray] = None,
                   base: float = 0.0, step: float = 1.0,
                   shape: Optional[tuple] = None) -> np.ndarray:
    """Combine slicing confidence, |score| and missing mask -> float32 [0,1].

    Returns shape (N,) by default, or ``shape`` (rows, cols) when given.
    ``levels_or_scores`` drive soft_slice when soft_conf is None; when
    soft_conf is provided they are ignored for slicing (but kept for API
    symmetry with the stencil path). Pass ``scores`` for the MF |score|
    channel. missing=True forces conf=0.
    """
    L = int(n_levels)
    x = np.asarray(levels_or_scores, dtype=np.float64).reshape(-1)
    if soft_conf is None:
        _, sc = soft_slice(x, L, base=base, step=step, gray=False)
        sc = sc.astype(np.float32)
    else:
        sc = np.asarray(soft_conf, dtype=np.float32).reshape(-1)
        if x.size not in (0, sc.size) and sc.size != x.size:
            raise ValueError("soft_conf length must match levels_or_scores")
    if scores is not None:
        s = np.asarray(scores, dtype=np.float64).reshape(-1)
        if s.size != sc.size:
            raise ValueError("scores length must match")
        abs_s = np.abs(s)
        med = float(np.median(abs_s)) if s.size else 0.0
        score_conf = (np.ones(s.shape, dtype=np.float32) if med < 1e-12
                      else np.clip(abs_s / med, 0.0, 1.0).astype(np.float32))
        conf = (sc * score_conf).astype(np.float32)
    else:
        conf = sc.astype(np.float32)
    if missing is not None:
        m = np.asarray(missing, dtype=bool).reshape(-1)
        if m.size != conf.size:
            raise ValueError("missing length must match")
        conf = np.where(m, np.float32(0.0), conf).astype(np.float32)
    conf = np.clip(conf, 0.0, 1.0).astype(np.float32)
    if shape is not None:
        return conf.reshape(shape)
    return conf


def to_image(conf_2d: np.ndarray, *, scale: int = 4) -> np.ndarray:
    """uint8 HxW grayscale preview (0=black/low conf, 255=white/high). No matplotlib."""
    c = np.asarray(conf_2d, dtype=np.float32)
    if c.ndim == 1:
        # assume square-ish
        n = int(np.sqrt(c.size))
        if n * n != c.size:
            raise ValueError("1-D conf needs an exact square length, or pass 2-D")
        c = c.reshape(n, n)
    img = np.clip(c * 255.0, 0, 255).astype(np.uint8)
    s = max(1, int(scale))
    if s > 1:
        img = np.repeat(np.repeat(img, s, axis=0), s, axis=1)
    return img


def erasures_from_map(conf: np.ndarray, bits_per_module: int, thresh: float = 0.3,
                      data_indices: Optional[np.ndarray] = None) -> np.ndarray:
    """Byte offsets for RS erasures. Optional data_indices select data modules.

    When data_indices is given, conf is gathered at those indices (data-module
    order) before mapping to byte offsets — matching the RS codec's payload
    module stream, not the full raster.
    """
    c = np.asarray(conf, dtype=np.float64).reshape(-1)
    if data_indices is not None:
        c = c[np.asarray(data_indices, dtype=np.int64)]
    return _c2e(c, bits_per_module, thresh=thresh)


def summarize(conf: np.ndarray, thresh: float = 0.3) -> dict:
    """mean / min / p10 / frac_below_thresh over finite values."""
    c = np.asarray(conf, dtype=np.float64).reshape(-1)
    c = c[np.isfinite(c)]
    if c.size == 0:
        return {"mean": 0.0, "min": 0.0, "p10": 0.0, "frac_below_thresh": 0.0, "n": 0}
    return {
        "mean": float(c.mean()),
        "min": float(c.min()),
        "p10": float(np.percentile(c, 10)),
        "frac_below_thresh": float((c < float(thresh)).mean()),
        "n": int(c.size),
    }
