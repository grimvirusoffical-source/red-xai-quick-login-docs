# Visual carrier: decode math for the red-X PNG carrier (package-local).
"""Red-SecretsXAI: decode math for the visual carrier.

Pure-numpy helpers for matched-filter module sampling against a known baked
Gaussian blur, soft-decision level slicing (Gray-coded), keyed pilot layout /
sync, ISI cancellation, and capacity-vs-blur Monte Carlo.

Conventions match redsecretsxai/_image.py (do not import it — stay standalone):
  - HDR_MODULES = 512 reserved header strip at the start of the module raster
  - Gray codes GRAY / _GRAY: {1:[0,1], 2:[0,1,3,2], 3:[0,1,3,2,6,7,5,4]}
  - A spacing from _params: A = {1:4, 2:2, 3:1.25}[bits] * (1.5 if m<=4 else 1.0)
  - sampling window via window(m) == _window(m)
  - separable Gaussian radius ceil(3*sigma), reflect edges
  - pilot fit: r ≈ gain*e + offset; reject gain < 0.3
  - ISI: 2-pass decision-feedback cancellation of blur leakage

Public API
----------
make_kernel, blur,
Grid, sample_modules,
subtract_dither, soft_slice, soft_llr,
default_prng, pilot_layout, fit_pilots, locate_grid,
cancel_isi, wiener_deconv, BLUR_UNDO_SIGMAS, simulate_ser, capacity_table,
amplitude, window, offsets, DEFAULTS, GRAY, HDR_MODULES
"""
from __future__ import annotations

import hashlib
import math
from dataclasses import dataclass
from pathlib import Path
from typing import Callable, Optional

import numpy as np

__all__ = [
    "HDR_MODULES", "GRAY", "DEFAULTS",
    "make_kernel", "blur", "window", "amplitude", "offsets",
    "Grid", "sample_modules",
    "subtract_dither", "soft_slice", "soft_llr",
    "default_prng", "pilot_layout", "fit_pilots", "locate_grid",
    "cancel_isi", "wiener_deconv", "BLUR_UNDO_SIGMAS", "simulate_ser", "capacity_table",
]

# ---------------------------------------------------------------------------
# Constants (parity with _image.py)
# ---------------------------------------------------------------------------
HDR_MODULES = 512  # reserved public-header strip at the start of the raster

GRAY = {
    1: [0, 1],
    2: [0, 1, 3, 2],
    3: [0, 1, 3, 2, 6, 7, 5, 4],
}

DEFAULTS = {
    "module_px": 5,
    "sigma": 0.9,            # or keyed in [0.7, 1.2]
    "bits": 2,               # 4 levels
    "n_levels": 4,
    "A": 2.0,                # half level spacing at m=5, bits=2
    "noise_frac": 0.75,      # max recommended amp/A (amp < half spacing = A)
    "n_pilots_rule": "max(32, n_data_modules // 40)",
    "sample_mode": "matched",  # prefer matched when sigma>=0.9 or m<=4
    "isi_passes": 2,
    "search_px": 2.0,
    "search_step": 0.25,
}


# ---------------------------------------------------------------------------
# Blur
# ---------------------------------------------------------------------------
def make_kernel(sigma: float) -> np.ndarray:
    """1-D separable Gaussian, sum=1, radius = ceil(3*sigma) (min 1)."""
    sigma = float(sigma)
    if sigma <= 0:
        raise ValueError("sigma must be > 0")
    r = max(1, int(math.ceil(3.0 * sigma)))
    x = np.arange(-r, r + 1, dtype=np.float64)
    k = np.exp(-x * x / (2.0 * sigma * sigma))
    return (k / k.sum()).astype(np.float32)


def blur(img: np.ndarray, sigma: float) -> np.ndarray:
    """Separable Gaussian blur, reflect edges, float32, 2-D only."""
    f = np.asarray(img, dtype=np.float32)
    if f.ndim != 2:
        raise ValueError("blur expects a 2-D array")
    k = make_kernel(sigma)
    r = len(k) // 2
    # horizontal
    p = np.pad(f, ((0, 0), (r, r)), mode="reflect")
    out = np.zeros_like(f)
    for i, w in enumerate(k):
        out += w * p[:, i:i + f.shape[1]]
    # vertical
    p = np.pad(out, ((r, r), (0, 0)), mode="reflect")
    out2 = np.zeros_like(f)
    for i, w in enumerate(k):
        out2 += w * p[i:i + f.shape[0], :]
    return out2


def window(m: int) -> tuple[int, int]:
    """Exclusive [lo, hi) sampling window inside a module — matches _window(m)."""
    if m <= 4:
        return 1, m - 1 if m == 4 else 2
    if m < 8:
        return 1, m - 1
    return 2, m - 2


def amplitude(module_px: int, n_levels: int) -> float:
    """Half level spacing A — same rule as _image._params."""
    bits = int(round(math.log2(n_levels)))
    if (1 << bits) != n_levels or bits not in (1, 2, 3):
        raise ValueError("n_levels must be 2, 4, or 8")
    small = module_px <= 4
    return {1: 4.0, 2: 2.0, 3: 1.25}[bits] * (1.5 if small else 1.0)


def offsets(levels: np.ndarray, n_levels: int, A: float) -> np.ndarray:
    """Signed level offsets: (2*i - (L-1)) * A."""
    L = n_levels
    return (2 * np.asarray(levels, dtype=np.float32) - (L - 1)) * float(A)


# ---------------------------------------------------------------------------
# Grid + sampling
# ---------------------------------------------------------------------------
@dataclass(frozen=True)
class Grid:
    """Module grid geometry. origin_* are the top-left pixel of module (0,0)."""
    origin_y: float
    origin_x: float
    module_px: int
    rows: int
    cols: int

    @property
    def m(self) -> int:
        return self.module_px

    @property
    def n_modules(self) -> int:
        return self.rows * self.cols


def _matched_template(m: int, kernel: np.ndarray) -> np.ndarray:
    """Blurred unit-module template restricted to the sampling window.

    A unit impulse covering the whole m×m module is blurred with the known
    kernel; we then keep only the [lo:hi, lo:hi] window used for sampling and
    L2-normalise so correlation is a matched filter (not just a mean).
    """
    field = np.ones((m, m), dtype=np.float32)
    # Pad so blur has room; blur the isolated module on a larger canvas then crop.
    pad = len(kernel) // 2
    canvas = np.zeros((m + 2 * pad, m + 2 * pad), dtype=np.float32)
    canvas[pad:pad + m, pad:pad + m] = field
    # Apply separable blur manually on the small canvas (reflect).
    r = pad
    p = np.pad(canvas, ((0, 0), (r, r)), mode="reflect")
    tmp = np.zeros_like(canvas)
    for i, w in enumerate(kernel):
        tmp += w * p[:, i:i + canvas.shape[1]]
    p = np.pad(tmp, ((r, r), (0, 0)), mode="reflect")
    blurred = np.zeros_like(canvas)
    for i, w in enumerate(kernel):
        blurred += w * p[i:i + canvas.shape[0], :]
    mod = blurred[pad:pad + m, pad:pad + m]
    lo, hi = window(m)
    tmpl = mod[lo:hi, lo:hi].astype(np.float64)
    nrm = np.sqrt((tmpl * tmpl).sum())
    if nrm < 1e-12:
        tmpl = np.ones_like(tmpl) / max(tmpl.size, 1)
    else:
        tmpl = tmpl / nrm
    return tmpl.astype(np.float32)


def sample_modules(
    img: np.ndarray,
    grid: Grid,
    kernel: Optional[np.ndarray] = None,
    *,
    sigma: Optional[float] = None,
    mode: str = "matched",
) -> np.ndarray:
    """Sample one float level per module.

    mode='matched' (default): correlate each module window with a blurred
    unit-module template built from ``kernel`` / ``sigma``. Prefer this when
    sigma >= 0.9 or module_px <= 4.
    mode='centre': mean of the _window(m) region — parity with _image._sample.
    """
    f = np.asarray(img, dtype=np.float32)
    if f.ndim != 2:
        raise ValueError("sample_modules expects a 2-D image")
    m = grid.module_px
    lo, hi = window(m)
    rows, cols = grid.rows, grid.cols
    oy, ox = float(grid.origin_y), float(grid.origin_x)

    # Integer origin for the reshape fast path; sub-pixel via bilinear crop.
    if abs(oy - round(oy)) < 1e-9 and abs(ox - round(ox)) < 1e-9:
        iy, ix = int(round(oy)), int(round(ox))
        patch = f[iy:iy + rows * m, ix:ix + cols * m]
        if patch.shape != (rows * m, cols * m):
            raise ValueError("image too small for grid")
        blocks = patch.reshape(rows, m, cols, m)
        windows = blocks[:, lo:hi, :, lo:hi]  # (rows, wh, cols, ww)
    else:
        # Sub-pixel: extract each module with bilinear sampling of the window.
        wh, ww = hi - lo, hi - lo
        windows = np.empty((rows, wh, cols, ww), dtype=np.float32)
        ys = np.arange(lo, hi, dtype=np.float64)
        xs = np.arange(lo, hi, dtype=np.float64)
        for r in range(rows):
            for c in range(cols):
                yy = oy + r * m + ys
                xx = ox + c * m + xs
                windows[r, :, c, :] = _bilinear_patch(f, yy, xx)

    if mode == "centre":
        return windows.mean(axis=(1, 3)).reshape(-1).astype(np.float32)

    if mode != "matched":
        raise ValueError("mode must be 'matched' or 'centre'")

    if kernel is None:
        if sigma is None:
            raise ValueError("matched mode needs kernel= or sigma=")
        kernel = make_kernel(sigma)
    tmpl = _matched_template(m, kernel)  # (wh, ww)
    # Correlate: sum over window dims of windows * tmpl, then scale so a flat
    # unit module yields ~1 (matched filter output ≈ amplitude estimate).
    # With L2-normalised tmpl the raw correlation of a flat-a field is
    # a * sum(tmpl). Recover amplitude via / sum(tmpl) when sum>0, else mean.
    s = float(tmpl.sum())
    corr = np.tensordot(windows, tmpl, axes=([1, 3], [0, 1]))  # (rows, cols)
    if abs(s) > 1e-12:
        levels = (corr / s).reshape(-1)
    else:
        levels = windows.mean(axis=(1, 3)).reshape(-1)
    return levels.astype(np.float32)


def _bilinear_patch(f: np.ndarray, yy: np.ndarray, xx: np.ndarray) -> np.ndarray:
    """Bilinear sample of f at the outer product of 1-D yy, xx coordinates."""
    H, W = f.shape
    yy = np.asarray(yy, dtype=np.float64)
    xx = np.asarray(xx, dtype=np.float64)
    y0 = np.floor(yy).astype(np.int64)
    x0 = np.floor(xx).astype(np.int64)
    y1 = y0 + 1
    x1 = x0 + 1
    wy = (yy - y0).astype(np.float32)
    wx = (xx - x0).astype(np.float32)
    y0 = np.clip(y0, 0, H - 1)
    y1 = np.clip(y1, 0, H - 1)
    x0 = np.clip(x0, 0, W - 1)
    x1 = np.clip(x1, 0, W - 1)
    # Build 2-D patch
    out = np.empty((len(yy), len(xx)), dtype=np.float32)
    for i, (ya, yb, wyi) in enumerate(zip(y0, y1, wy)):
        row0 = f[ya]
        row1 = f[yb]
        v00 = row0[x0]
        v01 = row0[x1]
        v10 = row1[x0]
        v11 = row1[x1]
        top = v00 * (1 - wx) + v01 * wx
        btm = v10 * (1 - wx) + v11 * wx
        out[i] = top * (1 - wyi) + btm * wyi
    return out


# ---------------------------------------------------------------------------
# Soft decision
# ---------------------------------------------------------------------------
def subtract_dither(levels_raw: np.ndarray, dither: np.ndarray) -> np.ndarray:
    """Subtract keyed per-module dither / base from raw samples."""
    a = np.asarray(levels_raw, dtype=np.float32)
    d = np.asarray(dither, dtype=np.float32)
    if a.shape != d.shape:
        raise ValueError("levels_raw and dither must have the same shape")
    return a - d


def soft_slice(
    levels: np.ndarray,
    n_levels: int,
    *,
    base: float = 0.0,
    step: float = 1.0,
    gray: bool = True,
) -> tuple[np.ndarray, np.ndarray]:
    """Hard decisions + confidence in [0, 1].

    Ideal constellation centres sit at ``base + i * step`` for
    i = 0..n_levels-1. Returns ``(hard, confidence)``:

    - ``hard``: int32 constellation indices 0..L-1, or — when ``gray=True``
      and n_levels is 2/4/8 — the Gray-coded symbol values
      ``GRAY[bits][i]`` matching ``_image._GRAY``.
    - ``confidence``: distance to nearest decision boundary / (half
      spacing), clipped to [0, 1] (1 at a centre, 0 on a boundary).
    """
    x = np.asarray(levels, dtype=np.float64)
    L = int(n_levels)
    if L < 2:
        raise ValueError("n_levels must be >= 2")
    step = float(step)
    base = float(base)
    if step <= 0:
        raise ValueError("step must be > 0")
    z = (x - base) / step
    idx = np.clip(np.rint(z), 0, L - 1).astype(np.int32)
    dist = np.abs(z - idx.astype(np.float64))
    # half-spacing in z-units is 0.5; dist_to_boundary = 0.5 - dist
    conf = np.clip(1.0 - 2.0 * dist, 0.0, 1.0).astype(np.float32)
    if gray:
        bits = int(round(math.log2(L))) if L in (2, 4, 8) else 0
        if bits in GRAY:
            idx = np.asarray(GRAY[bits], dtype=np.int32)[idx]
    return idx, conf


def soft_llr(
    levels: np.ndarray,
    n_levels: int,
    base: float = 0.0,
    step: float = 1.0,
) -> np.ndarray:
    """Per-bit log-likelihood ratios, shape (n_modules, bits_per_sym).

    Positive LLR ⇒ bit closer to 0 under AWGN assumption around the
    nearest constellation. Uses Gray labelling from GRAY.
    """
    x = np.asarray(levels, dtype=np.float64)
    L = int(n_levels)
    bits = int(round(math.log2(L)))
    if (1 << bits) != L or bits not in GRAY:
        raise ValueError("n_levels must be 2, 4, or 8")
    step = float(step)
    base = float(base)
    gray = np.asarray(GRAY[bits], dtype=np.int32)  # index -> gray value
    centres = base + np.arange(L, dtype=np.float64) * step
    # Soft bit: for each bit position, LLR = log P(b=0)/P(b=1)
    # Approx under equal prior + Gaussian: sum_i exp(-(x-c_i)^2/2s^2) over b=0 vs b=1.
    # Noise scale ≈ step/2 (half spacing).
    sigma2 = (step / 2.0) ** 2
    if sigma2 < 1e-18:
        sigma2 = 1e-18
    d2 = (x[:, None] - centres[None, :]) ** 2  # (N, L)
    logp = -0.5 * d2 / sigma2
    # stable logsumexp per bit
    out = np.empty((x.shape[0], bits), dtype=np.float32)
    for b in range(bits):
        # bit b of gray value (MSB = bit 0 to match _bytes_to_syms packing)
        shift = bits - 1 - b
        bit_of = (gray >> shift) & 1
        mask0 = bit_of == 0
        mask1 = ~mask0
        def _lse(rows):
            if rows.size == 0:
                return np.full(x.shape[0], -1e30)
            m = rows.max(axis=1)
            return m + np.log(np.exp(rows - m[:, None]).sum(axis=1) + 1e-300)
        l0 = _lse(logp[:, mask0])
        l1 = _lse(logp[:, mask1])
        out[:, b] = (l0 - l1).astype(np.float32)
    return out


# ---------------------------------------------------------------------------
# Pilots / sync
# ---------------------------------------------------------------------------
def default_prng(seed: bytes, label: bytes, n: int) -> np.ndarray:
    """SHA-256 counter-mode PRNG → n uint8 bytes.

    For i in 0..ceil(n/32)-1: SHA256(seed || label || i_be4) → 32 bytes.
    """
    seed = bytes(seed)
    label = bytes(label)
    n = int(n)
    if n < 0:
        raise ValueError("n must be >= 0")
    out = bytearray()
    i = 0
    while len(out) < n:
        block = hashlib.sha256(seed + label + i.to_bytes(4, "big")).digest()
        out.extend(block)
        i += 1
    return np.frombuffer(bytes(out[:n]), dtype=np.uint8).copy()


def pilot_layout(
    seed: bytes,
    rows: int,
    cols: int,
    n_pilots: int,
    n_levels: int,
    prng: Callable[[bytes, bytes, int], np.ndarray] = default_prng,
) -> dict:
    """Keyed pilot module indices + expected constellation levels.

    Reserves HDR_MODULES=512 modules at the start of the raster (row-major
    index 0..511) for the public header strip — same as _Layout. Pilots are
    the first ``n_pilots`` entries of a keyed permutation of the remaining
    modules. Deterministic: same seed ⇒ same layout.
    """
    N = int(rows) * int(cols)
    if N <= HDR_MODULES:
        raise ValueError("grid too small for HDR_MODULES=%d" % HDR_MODULES)
    nd = N - HDR_MODULES
    n_pilots = int(n_pilots)
    if n_pilots < 1 or n_pilots > nd:
        raise ValueError("n_pilots out of range")
    L = int(n_levels)
    # keyed permutation of non-header modules
    raw = prng(seed, b"perm", 4 * nd)
    keys = np.frombuffer(raw.tobytes(), dtype=">u4")  # big-endian for portability
    # Use little-endian to match numpy default of _image (which uses <u4 from ChaCha);
    # for SHA-256 counter mode either is fine as long as deterministic. Spec says
    # "first n_pilots of keyed permutation" — use stable argsort of uint32 keys.
    keys = np.frombuffer(raw.tobytes()[: 4 * nd], dtype="<u4")
    order = np.argsort(keys, kind="stable") + HDR_MODULES
    indices = order[:n_pilots].astype(np.int32)
    lv = (prng(seed, b"pilot", n_pilots).astype(np.int32) % L)
    return {"indices": indices, "levels": lv}


def fit_pilots(
    observed: np.ndarray,
    expected_offsets: np.ndarray,
) -> tuple[float, float]:
    """Least-squares r ≈ gain * e + offset. Raises if gain < 0.3 or non-finite."""
    r = np.asarray(observed, dtype=np.float64).reshape(-1)
    e = np.asarray(expected_offsets, dtype=np.float64).reshape(-1)
    if r.shape != e.shape or r.size < 2:
        raise ValueError("observed/expected size mismatch")
    M = np.stack([e, np.ones_like(e)], axis=1)
    (gain, offset), *_ = np.linalg.lstsq(M, r, rcond=None)
    if not np.isfinite(gain) or not np.isfinite(offset) or gain < 0.3:
        raise ValueError("pilot check failed (gain=%.4g)" % gain)
    return float(gain), float(offset)


def locate_grid(
    img: np.ndarray,
    module_px: int,
    rows: int,
    cols: int,
    pilot_indices: np.ndarray,
    pilot_levels: np.ndarray,
    n_levels: int,
    A: float,
    sigma: float,
    search_px: float = 2.0,
    step: float = 0.25,
) -> dict:
    """Sub-pixel origin search by correlating pilots on a small grid.

    Returns {"origin_y", "origin_x", "score"} for the best match. The image
    is assumed to already have the carrier/base subtracted (residual field),
    or to be a synthetic residual of offsets only.
    """
    f = np.asarray(img, dtype=np.float32)
    m = int(module_px)
    kernel = make_kernel(sigma)
    L = int(n_levels)
    pilots = np.asarray(pilot_indices, dtype=np.int32)
    plv = np.asarray(pilot_levels, dtype=np.int32)
    expected = offsets(plv, L, A)

    best = {"origin_y": 0.0, "origin_x": 0.0, "score": -1e30}
    deltas = np.arange(-search_px, search_px + 1e-9, step, dtype=np.float64)
    # Assume nominal origin (0,0); search around it.
    for dy in deltas:
        for dx in deltas:
            g = Grid(origin_y=float(dy), origin_x=float(dx),
                     module_px=m, rows=rows, cols=cols)
            try:
                samp = sample_modules(f, g, kernel=kernel, mode="matched")
            except ValueError:
                continue
            rp = samp[pilots]
            # score = negative residual energy after best gain/offset fit
            M = np.stack([expected, np.ones_like(expected)], 1)
            try:
                (gain, off), residual, *_ = np.linalg.lstsq(M, rp.astype(np.float64), rcond=None)
            except np.linalg.LinAlgError:
                continue
            if gain < 0.1 or not np.isfinite(gain):
                continue
            pred = gain * expected + off
            score = -float(np.mean((rp - pred) ** 2))
            # prefer higher gain slightly
            score += 0.01 * float(gain)
            if score > best["score"]:
                best = {"origin_y": float(dy), "origin_x": float(dx), "score": score}
    return best


# ---------------------------------------------------------------------------
# ISI cancellation
# ---------------------------------------------------------------------------
def cancel_isi(
    resid_samples: np.ndarray,
    levels: np.ndarray,
    grid: Grid,
    sigma: float,
    gain: float,
    A: float,
    n_levels: int,
    passes: int = 2,
    *,
    offset: float = 0.0,
    pilot_indices: Optional[np.ndarray] = None,
    pilot_levels: Optional[np.ndarray] = None,
    header_modules: int = HDR_MODULES,
    header_amp: Optional[float] = None,
    header_bits: Optional[np.ndarray] = None,
    sample_mode: str = "centre",
) -> np.ndarray:
    """Decision-feedback cancellation of inter-module blur leakage.

    Each pass predicts the blurred+sampled field from the current hard levels,
    removes the ISI (prediction minus own-module term c0*off), then re-slices
    with ``z = (cleaned - offset) / (gain*c0*A)``.

    Header / pilot / offset handling :
      * ``offset`` = pilot-fit additive o. Pass the residual samples r AS-IS
        (do not pre-subtract o); the return value is in the same space as
        ``resid_samples`` (i.e. still contains o). The ISI prediction itself
        is offset-free, since the blur of a constant field is that constant.
      * ``header_amp`` (HA): if set, the first ``header_modules`` are treated as
        1-bit bipolar ±HA in the prediction; ``header_bits`` (bool) gives the
        signs, default ``resid[:N] > offset``. Header levels are not re-sliced.
      * ``pilot_indices`` / ``pilot_levels``: pilots are pinned to their known
        levels before every prediction.
    Old call ``cancel_isi(r, lv, grid, sigma, gain, A, L)`` is unchanged
    (offset=0, header treated like data levels).
    """
    r = np.asarray(resid_samples, dtype=np.float32).copy()
    lv = np.asarray(levels, dtype=np.int32).copy()
    m = grid.module_px
    S_rows, S_cols = grid.rows, grid.cols
    L = int(n_levels)
    N = S_rows * S_cols
    o = float(offset)
    hN = int(min(max(header_modules, 0), N))
    if header_amp is not None:
        if header_bits is None:
            hb = r[:hN] > o
        else:
            hb = np.asarray(header_bits, dtype=bool)[:hN]
            if hb.shape[0] != hN:
                raise ValueError("header_bits must have length header_modules")
    pil = None
    if pilot_indices is not None:
        if pilot_levels is None:
            raise ValueError("pilot_levels required with pilot_indices")
        pil = np.asarray(pilot_indices, dtype=np.int64)
        plv = np.asarray(pilot_levels, dtype=np.int32)

    eye = np.zeros(9, dtype=np.float32)
    eye[4] = 1.0
    c0 = float(sample_modules(blur(_tile(eye, 3, 3, m), sigma),
                              Grid(0, 0, m, 3, 3), sigma=sigma, mode=sample_mode)[4])
    if abs(c0) < 1e-8:
        c0 = 1.0
    denom = float(gain) * c0 * float(A)
    full = Grid(0, 0, m, S_rows, S_cols)

    cleaned = r
    for _ in range(int(passes)):
        if pil is not None:
            lv[pil] = plv
        off = offsets(lv, L, A)
        if header_amp is not None:
            off[:hN] = np.where(hb, float(header_amp), -float(header_amp))
        pred = sample_modules(blur(_tile(off, S_rows, S_cols, m), sigma), full,
                              sigma=sigma, mode=sample_mode) * float(gain)
        cleaned = (r - (pred - off * c0 * float(gain))).astype(np.float32)
        if abs(denom) < 1e-12:
            break
        z = (cleaned - o) / denom
        new = np.clip(np.rint((z + (L - 1)) / 2.0), 0, L - 1).astype(np.int32)
        if header_amp is not None:
            new[:hN] = np.where(hb, L - 1, 0)
        lv = new
    if pil is not None:
        lv[pil] = plv
    return cleaned.astype(np.float32)


def _tile(vals: np.ndarray, rows: int, cols: int, m: int) -> np.ndarray:
    v = np.asarray(vals, dtype=np.float32).reshape(rows, cols)
    return np.repeat(np.repeat(v, m, 0), m, 1)


# ---------------------------------------------------------------------------
# External blur undo (decoder-side; format unchanged)
# ---------------------------------------------------------------------------
# Pillow ImageFilter.GaussianBlur(radius=1.0) on top of the baked carrier sigma
# raises module SER from ~0 to ~2% at bits=2 (≈19 byte errors/cw > RS t=16).
# A short Wiener ladder at these sigmas restores SER≈0. Order is measured.
BLUR_UNDO_SIGMAS = (0.70, 0.85)  # primary; ladder caps here for budget
BLUR_UNDO_SIGMAS_EXTRA = (0.55, 1.00)  # only if budget remains


def wiener_deconv(img: np.ndarray, sigma: float, k: float = 0.01) -> np.ndarray:
    """Gaussian-PSF Wiener deconvolution (FFT).

    ``img`` : HxW or HxWxC float/uint8. Returns same shape, uint8 if input was
    integer-like, else float32 in [0, 255].
    """
    a = np.asarray(img, dtype=np.float32)
    H, W = a.shape[:2]
    y = np.fft.fftfreq(H)[:, None]
    x = np.fft.fftfreq(W)[None, :]
    G = np.exp(-2.0 * (np.pi * float(sigma)) ** 2 * (x * x + y * y))
    F = (G / (G * G + float(k))).astype(np.float32)
    if a.ndim == 2:
        out = np.fft.irfft2(np.fft.rfft2(a) * F[:, : W // 2 + 1], s=(H, W))
    else:
        out = np.fft.irfft2(
            np.fft.rfft2(a, axes=(0, 1)) * F[:, : W // 2 + 1, None], s=(H, W), axes=(0, 1)
        )
    out = np.clip(out, 0, 255)
    if np.issubdtype(np.asarray(img).dtype, np.integer):
        return np.rint(out).astype(np.uint8)
    return out.astype(np.float32)


# ---------------------------------------------------------------------------
# Capacity vs blur
# ---------------------------------------------------------------------------
def simulate_ser(
    module_px: int,
    sigma: float,
    n_levels: int,
    noise_frac: float,
    trials: int = 2000,
    seed: int = 0,
) -> float:
    """Monte Carlo symbol error rate under blur + uniform noise.

    Tiles random levels, applies blur(sigma), adds uniform noise of amplitude
    ``noise_frac * A``, samples with matched filter, soft_slices, returns SER.
    """
    m = int(module_px)
    L = int(n_levels)
    A = amplitude(m, L)
    amp = float(noise_frac) * A
    rng = np.random.default_rng(int(seed))
    # Use a modest grid so edge effects exist but runtime stays low.
    # trials = number of modules scored (possibly across several tiles).
    side = 8  # 8x8 = 64 modules per tile
    n_tiles = max(1, (int(trials) + side * side - 1) // (side * side))
    errors = 0
    total = 0
    kernel = make_kernel(sigma)
    grid = Grid(0, 0, m, side, side)
    for t in range(n_tiles):
        lv = rng.integers(0, L, size=side * side, dtype=np.int32)
        field = _tile(offsets(lv, L, A), side, side, m)
        blurred = blur(field, sigma)
        if amp > 0:
            noise = (rng.random(blurred.shape, dtype=np.float32) * 2 - 1) * amp
            blurred = blurred + noise
        samp = sample_modules(blurred, grid, kernel=kernel, mode="matched")
        # Normalise: matched filter on unit module gives c0-ish scale.
        # Map samples back to constellation index via centres at offsets.
        # centres = (2i-(L-1))*A * c0_eff; estimate c0_eff from a quick probe
        # or just soft_slice with base/step on the offset axis.
        # After blur, amplitude is attenuated by c0. Estimate from pilots-like
        # mean absolute: use known A and fit scale from all (oracle for SER).
        # Spec: soft_slice after matched sample — use bipolar centres.
        # Estimate gain from correlation with ideal offsets of the TRUE levels
        # would be cheating for SER of a blind decoder; instead normalise by
        # the known own-module gain c0 (decoder knows sigma, m).
        eye = np.zeros(9, np.float32); eye[4] = 1.0
        c0 = float(sample_modules(
            blur(_tile(eye, 3, 3, m), sigma),
            Grid(0, 0, m, 3, 3), kernel=kernel, mode="matched",
        )[4])
        if abs(c0) < 1e-8:
            c0 = 1.0
        # samp ≈ c0 * offset = c0 * (2i-(L-1))*A
        # continuous index: z = samp/(c0*A); i = (z+(L-1))/2
        z = samp / (c0 * A)
        cont = (z + (L - 1)) / 2.0  # centres at 0,1,...,L-1
        hard, _ = soft_slice(cont, L, base=0.0, step=1.0, gray=False)
        n = min(side * side, int(trials) - total)
        errors += int(np.count_nonzero(hard[:n] != lv[:n]))
        total += n
        if total >= int(trials):
            break
    return errors / max(total, 1)


def capacity_table(path: Optional[str] = None) -> str:
    """Sweep module × sigma × n_levels → markdown table; also write file."""
    modules = [3, 4, 5, 6, 7, 8]
    sigmas = [0.7, 0.9, 1.2]
    levels_list = [2, 4, 8]
    noise_frac = 0.3  # representative mid-range noise for the table
    lines = [
        "# Capacity vs blur (symbol error rate)",
        "",
        "Monte Carlo via `simulate_ser` (matched-filter sampling, "
        "noise_frac=%.2f, trials≈2048/cell). "
        "A follows `_params`: {1:4, 2:2, 3:1.25}[bits]×(1.5 if m≤4)." % noise_frac,
        "",
        "| module_px | sigma | n_levels | bits | A | SER |",
        "|----------:|------:|---------:|-----:|--:|----:|",
    ]
    results = []
    for m in modules:
        for sig in sigmas:
            for L in levels_list:
                bits = int(round(math.log2(L)))
                A = amplitude(m, L)
                ser = simulate_ser(m, sig, L, noise_frac, trials=2048, seed=m * 100 + int(sig * 10) + L)
                results.append((m, sig, L, bits, A, ser))
                lines.append(
                    "| %d | %.1f | %d | %d | %.2f | %.4f |"
                    % (m, sig, L, bits, A, ser)
                )

    lines += [
        "",
        "## Recommended defaults",
        "",
        "- **module_px = 5**, **bits = 2** (4 levels), **sigma ≈ 0.9** "
        "(or keyed in [0.7, 1.2]), **A = 2.0**, **noise_frac ≤ 0.75**.",
        "- **n_pilots = max(32, n_data_modules // 40)**.",
        "- Prefer **matched-filter** sampling when sigma ≥ 0.9 or module_px ≤ 4; "
        "`centre` mode is fine for large modules / light blur.",
        "- ISI cancellation: **2 passes** of decision feedback (see `cancel_isi`).",
        "",
        "### Why these defaults",
        "",
    ]
    # Highlight SER at the recommended cell (+ stress at noise_frac=0.75)
    rec = [r for r in results if r[0] == 5 and abs(r[1] - 0.9) < 1e-9 and r[2] == 4]
    if rec:
        lines.append(
            "- At module=5, sigma=0.9, 4 levels, noise_frac=0.3: "
            "**SER ≈ %.4f** (target < 0.05 before ECC)." % rec[0][5]
        )
    ser75 = simulate_ser(5, 0.9, 4, 0.75, trials=2048, seed=75)
    lines.append(
        "- Same cell at noise_frac=0.75 (max recommended): **SER ≈ %.4f**." % ser75
    )
    # Stress corner: small module + strong blur
    lines.append(
        "- Stress corners at noise_frac=0.3: m=3/σ=1.2/L=4 SER=%.4f; "
        "m=3/σ=1.2/L=8 SER=%.4f; m=4/σ=1.2/L=8 SER=%.4f."
        % (
            [r[5] for r in results if r[0] == 3 and abs(r[1] - 1.2) < 1e-9 and r[2] == 4][0],
            [r[5] for r in results if r[0] == 3 and abs(r[1] - 1.2) < 1e-9 and r[2] == 8][0],
            [r[5] for r in results if r[0] == 4 and abs(r[1] - 1.2) < 1e-9 and r[2] == 8][0],
        )
    )
    good = [r for r in results if r[5] < 0.05]
    lines.append(
        "- Cells with SER < 0.05 at noise_frac=0.3: %d / %d."
        % (len(good), len(results))
    )
    lines.append(
        "- Prefer bits=2 for the default carrier; bits=3 needs m≥5 and σ≤0.9 "
        "(or accept higher ECC overhead). Stronger blur (σ=1.2) with m≤3 is fragile."
    )
    lines.append("")

    text = "\n".join(lines) + "\n"
    out = Path(path) if path else Path(__file__).resolve().parent / "capacity-table.md"
    out.write_text(text)
    return text
