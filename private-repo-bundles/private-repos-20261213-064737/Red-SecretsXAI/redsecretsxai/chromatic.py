# Visual carrier: chromatic helpers (package-local).
"""Red-SecretsXAI: chromatic differential parity (cross-channel check cells).

Keyed check cells encode parity of neighboring red-channel payload levels into
G/B (chroma) offsets.  Without K_vis an attacker cannot tell which cells are
checks vs data, and the parity bits look like ordinary chaff.

Decoder: recompute layout from K_vis, read soft G/B at check cells, compare to
parity of soft-sliced red neighbors → mismatch mask for erasures / confidence.
"""
from __future__ import annotations

import importlib.util
from pathlib import Path
from typing import Optional

import numpy as np

__all__ = [
    "parity_layout", "encode_parity", "check_parity",
    "apply_chroma_field", "DEFAULT_RATE", "CHROMA_AMP",
]

DEFAULT_RATE = 1.0 / 16.0
CHROMA_AMP = 6.0  # G/B offset amplitude for parity bit (±)


def _ks(kvis, label, n):
    p = Path(__file__).resolve().parent / "chaff.py"
    spec = importlib.util.spec_from_file_location("_rsx_chaff_chr", p)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod.ks(kvis, label, n)


def parity_layout(
    kvis: bytes,
    n_modules: int,
    *,
    rate: float = DEFAULT_RATE,
    n_levels: int = 4,
    exclude: Optional[np.ndarray] = None,
) -> dict:
    """Choose keyed check cells + neighbor bindings.

    Returns
    -------
    dict with:
      indices : (K,) int32 — check cell module indices
      neighbors : (K, 4) int32 — up to 4 neighbor indices (wrap / clamp);
                  unused slots = -1
      polarity : (K,) float32 ±1 — keyed sign for chroma encoding
      n_levels : int — constellation size used for parity folding

    Roughly ``rate * N`` check cells (at least 1 if N>0), drawn from a keyed
    permutation of non-excluded modules.
    """
    N = int(n_modules)
    if N < 2:
        raise ValueError("n_modules must be >= 2")
    if not (0.0 < float(rate) <= 0.5):
        raise ValueError("rate must be in (0, 0.5]")
    n_levels = int(n_levels)
    K = max(1, int(round(N * float(rate))))
    K = min(K, N // 2)

    raw = _ks(kvis, b"chroma/perm", 4 * N)
    keys = np.frombuffer(raw.tobytes()[: 4 * N], "<u4")
    order = np.argsort(keys, kind="stable").astype(np.int32)
    if exclude is not None:
        ex = set(int(x) for x in np.asarray(exclude).reshape(-1).tolist())
        order = np.array([i for i in order if i not in ex], np.int32)
    if order.size < K:
        raise ValueError("not enough candidates for check cells")
    indices = order[:K].copy()

    # Neighbors: ±1 in row-major on a square-ish grid guess; clamp.
    side = int(np.ceil(N ** 0.5))
    neighbors = np.full((K, 4), -1, np.int32)
    for ki, idx in enumerate(indices.tolist()):
        r, c = divmod(int(idx), side)
        cand = []
        for dr, dc in ((-1, 0), (1, 0), (0, -1), (0, 1)):
            rr, cc = r + dr, c + dc
            j = rr * side + cc
            if 0 <= rr < side and 0 <= cc < side and 0 <= j < N and j != idx:
                cand.append(j)
        for t, j in enumerate(cand[:4]):
            neighbors[ki, t] = j

    pol_b = _ks(kvis, b"chroma/pol", K)
    polarity = np.where(pol_b & 1, 1.0, -1.0).astype(np.float32)
    return {
        "indices": indices,
        "neighbors": neighbors,
        "polarity": polarity,
        "n_levels": n_levels,
        "side_guess": side,
    }


def _parity_bits(levels: np.ndarray, neighbors: np.ndarray, n_levels: int) -> np.ndarray:
    """Parity of neighbor level indices mod 2 (ignore -1 slots)."""
    lv = np.asarray(levels, np.int32).reshape(-1)
    K = neighbors.shape[0]
    bits = np.zeros(K, np.int32)
    for i in range(K):
        acc = 0
        for j in neighbors[i]:
            if j < 0:
                continue
            acc ^= int(lv[int(j)]) & 1  # LSB of level index
        bits[i] = acc
    return bits


def encode_parity(
    red_levels: np.ndarray,
    layout: dict,
    *,
    chroma_amp: float = CHROMA_AMP,
) -> dict:
    """Compute G/B offsets for check cells from red level parity.

    ``red_levels`` : int level index per module (0..n_levels-1), length N.
    Returns dict:
      g_off, b_off : float32 length N (zero except at check cells)
      parity_bits : (K,) the encoded bits
    G gets +pol*amp for bit1 / -pol*amp for bit0; B gets the opposite
    (differential chroma) so mean G+B stays near 0.
    """
    lv = np.asarray(red_levels, np.int32).reshape(-1)
    idx = layout["indices"]
    N = lv.size
    bits = _parity_bits(lv, layout["neighbors"], layout["n_levels"])
    g_off = np.zeros(N, np.float32)
    b_off = np.zeros(N, np.float32)
    amp = float(chroma_amp)
    pol = layout["polarity"]
    for i, cell in enumerate(idx.tolist()):
        # Map bit {0,1} → signed ±1 then * polarity * amp
        signed = (1.0 if bits[i] else -1.0) * float(pol[i]) * amp
        g_off[cell] = signed
        b_off[cell] = -signed
    return {"g_off": g_off, "b_off": b_off, "parity_bits": bits}


def check_parity(
    soft_red_levels: np.ndarray,
    soft_g: np.ndarray,
    soft_b: np.ndarray,
    layout: dict,
    *,
    chroma_amp: float = CHROMA_AMP,
) -> dict:
    """Compare observed chroma at check cells to expected parity of soft red.

    ``soft_red_levels`` : int or float — if float, rint+clip to levels.
    ``soft_g``, ``soft_b`` : per-module sampled G/B residuals (float).

    Returns mismatches bool (K,), expected_bits, observed_bits, scores.
    """
    n_levels = int(layout["n_levels"])
    red = np.asarray(soft_red_levels)
    if np.issubdtype(red.dtype, np.floating):
        red_i = np.clip(np.rint(red), 0, n_levels - 1).astype(np.int32)
    else:
        red_i = np.asarray(red, np.int32)
    expected = _parity_bits(red_i, layout["neighbors"], n_levels)
    idx = layout["indices"]
    g = np.asarray(soft_g, np.float32).reshape(-1)[idx]
    b = np.asarray(soft_b, np.float32).reshape(-1)[idx]
    # Differential score: (G - B) / 2 should ≈ pol * amp * signed_bit
    diff = 0.5 * (g - b)
    pol = layout["polarity"]
    # Undo polarity, then sign → bit
    undo = diff * pol
    observed = (undo > 0).astype(np.int32)
    mismatches = observed != expected
    return {
        "mismatches": mismatches,
        "expected_bits": expected,
        "observed_bits": observed,
        "scores": undo.astype(np.float32),
        "n_mismatch": int(mismatches.sum()),
        "n_check": int(idx.size),
    }


def apply_chroma_field(
    green: np.ndarray,
    blue: np.ndarray,
    g_off: np.ndarray,
    b_off: np.ndarray,
    *,
    side: int,
    module_px: int,
) -> tuple[np.ndarray, np.ndarray]:
    """Add per-module chroma offsets onto float HxW G/B fields (copies)."""
    m = int(module_px)
    G = np.array(green, np.float32, copy=True)
    B = np.array(blue, np.float32, copy=True)
    go = np.asarray(g_off, np.float32).reshape(-1)
    bo = np.asarray(b_off, np.float32).reshape(-1)
    N = side * side
    for i in range(N):
        if go[i] == 0 and bo[i] == 0:
            continue
        r, c = divmod(i, side)
        y0, x0 = r * m, c * m
        G[y0:y0 + m, x0:x0 + m] += float(go[i])
        B[y0:y0 + m, x0:x0 + m] += float(bo[i])
    return G, B
