# Visual carrier: constant-time sample helpers (package-local).
"""constant-time-style sampling helpers for the decoder hot path.

Rule: the decoder always samples the FULL rows*cols grid in raster order
(no early exits, no key-dependent windows), then selects keyed modules
(pilots / permutation from K_vis) with fixed-size mask operations, whose
work depends only on array *lengths*, never on index *values*.

Residual limits (honest): CPython + numpy are not constant-time. Cache
behaviour, allocator, and BLAS/ufunc internals can vary with data. These
helpers remove the obvious leaks (Python branches on secrets, data-dependent
fancy indexing in the selection step); the C++ port should implement
the same contract with branch-free loops. K_vis secrecy here is
obfuscation-grade only; confidentiality is the RSX AEAD.

API: sample_modules_ct, gather_ct, gather_masked, scatter_masked,
cancel_isi_ct, CANCEL_ISI_KWARGS.
"""
from __future__ import annotations

import inspect
import os
import sys
from typing import Optional

import numpy as np

_HERE = os.path.dirname(os.path.abspath(__file__))
if _HERE not in sys.path:
    sys.path.insert(0, _HERE)

import decode_math as _dm  # noqa: E402
from decode_math import Grid, HDR_MODULES  # noqa: E402

__all__ = ["sample_modules_ct", "gather_ct", "gather_masked", "scatter_masked",
           "cancel_isi_ct", "CANCEL_ISI_KWARGS"]

#: Keyword names accepted by decode_math.cancel_isi (integration check).
CANCEL_ISI_KWARGS = ("passes", "offset", "pilot_indices", "pilot_levels",
                     "header_modules", "header_amp", "header_bits", "sample_mode")


def sample_modules_ct(img: np.ndarray, grid: Grid, kernel: Optional[np.ndarray] = None,
                      *, sigma: Optional[float] = None, mode: str = "centre") -> np.ndarray:
    """Full-grid raster-order sampling (wraps decode_math.sample_modules).

    Always returns rows*cols float32 levels; mode is 'centre' or 'matched'
    (public parameters, not secrets). Geometry (grid) is public/located.
    """
    out = _dm.sample_modules(img, grid, kernel, sigma=sigma, mode=mode)
    if out.shape != (grid.rows * grid.cols,):  # shape check, not content
        raise ValueError("sample_modules returned wrong shape")
    return out


def gather_ct(values: np.ndarray, indices: np.ndarray) -> np.ndarray:
    """Plain ``values[indices]`` (fast, NOT constant-time). Use for public indices."""
    return np.asarray(values)[np.asarray(indices, dtype=np.int64)]


def gather_masked(values: np.ndarray, indices: np.ndarray, *, chunk: int = 256) -> np.ndarray:
    """CT primitive: out[j] = sum_i values[i] * (i == indices[j]).

    Every output touches every input once; work is len(indices)*len(values)
    regardless of index values. Chunked over indices to bound memory.
    Out-of-range indices yield 0 (no exception branch on secrets).
    """
    v = np.asarray(values, dtype=np.float64).reshape(-1)
    idx = np.asarray(indices, dtype=np.int64).reshape(-1)
    ar = np.arange(v.size, dtype=np.int64)
    out = np.empty(idx.size, dtype=np.float64)
    c = max(1, int(chunk))
    for s in range(0, idx.size, c):  # loop bound depends on length only
        mask = (idx[s:s + c, None] == ar[None, :])
        out[s:s + c] = mask.astype(np.float64) @ v
    return out.astype(np.asarray(values).dtype if np.issubdtype(np.asarray(values).dtype, np.floating) else np.float64)


def scatter_masked(base: np.ndarray, indices: np.ndarray, vals: np.ndarray,
                   *, chunk: int = 256) -> np.ndarray:
    """CT inverse: copy of ``base`` with base[indices[j]] = vals[j] via masks."""
    b = np.asarray(base, dtype=np.float64).reshape(-1).copy()
    idx = np.asarray(indices, dtype=np.int64).reshape(-1)
    w = np.asarray(vals, dtype=np.float64).reshape(-1)
    if w.size != idx.size:
        raise ValueError("indices/vals length mismatch")
    ar = np.arange(b.size, dtype=np.int64)
    c = max(1, int(chunk))
    for s in range(0, idx.size, c):
        mask = (idx[s:s + c, None] == ar[None, :]).astype(np.float64)
        hit = mask.max(axis=0) if mask.shape[0] else np.zeros_like(b)
        b = b * (1.0 - hit) + (mask.T @ w[s:s + c])
    return b


def cancel_isi_ct(resid_samples: np.ndarray, levels: np.ndarray, grid: Grid,
                  sigma: float, gain: float, A: float, n_levels: int, passes: int = 2,
                  *, offset: float = 0.0, pilot_indices: Optional[np.ndarray] = None,
                  pilot_levels: Optional[np.ndarray] = None,
                  header_modules: int = HDR_MODULES, header_amp: Optional[float] = None,
                  header_bits: Optional[np.ndarray] = None,
                  sample_mode: str = "centre") -> np.ndarray:
    """Drop-in for decode_math.cancel_isi (identical signature + output).

    cancel_isi already works on the full raster with vectorised ops; pilot
    pinning uses ``lv[pil] = plv`` internally (pilot indices from K_vis are
    obfuscation-grade). Swap freely: outputs are bit-identical.
    """
    return _dm.cancel_isi(resid_samples, levels, grid, sigma, gain, A, n_levels, passes,
                          offset=offset, pilot_indices=pilot_indices,
                          pilot_levels=pilot_levels, header_modules=header_modules,
                          header_amp=header_amp, header_bits=header_bits,
                          sample_mode=sample_mode)


def _signature_matches() -> bool:
    a = inspect.signature(_dm.cancel_isi).parameters
    b = inspect.signature(cancel_isi_ct).parameters
    return list(a) == list(b) and all(a[k].default == b[k].default for k in a
                                      if a[k].default is not inspect._empty)
