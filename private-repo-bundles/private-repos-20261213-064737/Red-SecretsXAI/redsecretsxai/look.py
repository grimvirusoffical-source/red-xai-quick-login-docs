# Visual carrier: look helpers (package-local).
"""Red-SecretsXAI: adaptive amplitude, procedural bg, red-X skeleton.

Pure-function look helpers.  Standalone (no import of _image.py).

Seed convention (locked)
--------------------------------
``skeleton_points`` / ``skeleton_mask`` take **K_vis** (the 32-byte visual
key: SHA-256(public_header_seed || b"rsx visual")), **NOT** the 16-byte
public header seed.  Encode and decode must pass the same K_vis bytes so
mark positions match.  Same rule for procedural_bg and the keyed half of
amplitude_mask.

Amplitude mask recomputation
----------------------------
``amplitude_mask`` is derived only from K_vis + public geometry
(module_px, rows, cols) — never from the payload.  Decoder regenerates the
identical mask with the same call.

Public API
----------
amplitude_mask, scale_amplitudes,
procedural_bg,
default_n_marks, skeleton_points, skeleton_mask, stamp_skeleton,
RED, BG
"""
from __future__ import annotations

import hashlib
from typing import Optional

import numpy as np
from PIL import Image, ImageDraw

__all__ = [
    "amplitude_mask", "scale_amplitudes",
    "procedural_bg",
    "default_n_marks", "skeleton_points", "skeleton_mask", "stamp_skeleton",
    "RED", "BG", "AMIN_DEFAULT", "AMAX_DEFAULT",
]

RED = (214, 11, 14)       # #D60B0E
BG = (18, 14, 15)
AMIN_DEFAULT = 0.55
AMAX_DEFAULT = 1.35


# ---------------------------------------------------------------- keyed stream
def _rotl(v, c):
    return ((v << np.uint32(c)) | (v >> np.uint32(32 - c))).astype(np.uint32)


def _chacha20(key: bytes, nbytes: int, nonce: bytes = b"\0" * 12, counter: int = 0) -> bytes:
    if len(key) != 32 or len(nonce) != 12:
        raise ValueError("chacha20 key/nonce size")
    nblk = max(1, -(-int(nbytes) // 64))
    const = np.frombuffer(b"expand 32-byte k", "<u4")
    k = np.frombuffer(key, "<u4")
    n = np.frombuffer(nonce, "<u4")
    st = np.empty((16, nblk), np.uint32)
    st[0:4] = const[:, None]
    st[4:12] = k[:, None]
    st[12] = (np.arange(nblk, dtype=np.uint64) + counter).astype(np.uint32)
    st[13:16] = n[:, None]
    x = [st[i].copy() for i in range(16)]

    def qr(a, b, c, d):
        x[a] += x[b]; x[d] = _rotl(x[d] ^ x[a], 16)
        x[c] += x[d]; x[b] = _rotl(x[b] ^ x[c], 12)
        x[a] += x[b]; x[d] = _rotl(x[d] ^ x[a], 8)
        x[c] += x[d]; x[b] = _rotl(x[b] ^ x[c], 7)

    with np.errstate(over="ignore"):
        for _ in range(10):
            qr(0, 4, 8, 12); qr(1, 5, 9, 13); qr(2, 6, 10, 14); qr(3, 7, 11, 15)
            qr(0, 5, 10, 15); qr(1, 6, 11, 12); qr(2, 7, 8, 13); qr(3, 4, 9, 14)
        out = np.stack(x) + st
    return out.T.astype("<u4").tobytes()[:nbytes]


def _ks(kvis: bytes, label: bytes, n: int) -> np.ndarray:
    if len(kvis) != 32:
        raise ValueError("kvis (K_vis) must be 32 bytes — not the 16-byte public header seed")
    sub = hashlib.sha256(bytes(kvis) + b"/" + bytes(label)).digest()
    return np.frombuffer(_chacha20(sub, int(n)), np.uint8)


def _gauss_blur(f: np.ndarray, sigma: float) -> np.ndarray:
    sigma = float(sigma)
    if sigma <= 0:
        return np.asarray(f, np.float32)
    r = max(1, int(np.ceil(3 * sigma)))
    x = np.arange(-r, r + 1, dtype=np.float64)
    k = np.exp(-x * x / (2 * sigma * sigma))
    k = (k / k.sum()).astype(np.float32)
    f = np.asarray(f, np.float32)
    p = np.pad(f, ((0, 0), (r, r)), mode="reflect")
    out = np.zeros_like(f)
    for i, w in enumerate(k):
        out += w * p[:, i:i + f.shape[1]]
    p = np.pad(out, ((r, r), (0, 0)), mode="reflect")
    out2 = np.zeros_like(f)
    for i, w in enumerate(k):
        out2 += w * p[i:i + f.shape[0], :]
    return out2


# ---------------------------------------------------------------- amplitude
def amplitude_mask(
    kvis: bytes,
    rows: int,
    cols: int,
    module_px: int,
    *,
    amin: float = AMIN_DEFAULT,
    amax: float = AMAX_DEFAULT,
    texture_sigma: float = 2.5,
) -> np.ndarray:
    """Per-module amplitude scale in [amin, amax], shape (rows*cols,), float32.

    Built from a keyed mid-frequency texture (K_vis only + geometry).  Busy
    (high local variance) regions → higher amplitude; flat regions → lower.
    Decoder recomputes with the same arguments — no payload dependence.
    """
    rows, cols, m = int(rows), int(cols), int(module_px)
    if rows < 1 or cols < 1 or m < 1:
        raise ValueError("rows/cols/module_px must be >= 1")
    if not (0 < amin <= amax):
        raise ValueError("need 0 < amin <= amax")
    H, W = rows * m, cols * m
    # Keyed white noise → blur into mid-frequency texture proxy.
    raw = _ks(kvis, b"look/amp_tex", H * W).astype(np.float32) / 255.0
    tex = _gauss_blur(raw.reshape(H, W), texture_sigma)
    # Local variance via blur(x^2) - blur(x)^2 on a module-scale window.
    win_sigma = max(1.0, 0.6 * m)
    mu = _gauss_blur(tex, win_sigma)
    mu2 = _gauss_blur(tex * tex, win_sigma)
    var = np.clip(mu2 - mu * mu, 0.0, None)
    # Module means of variance.
    blocks = var.reshape(rows, m, cols, m).mean(axis=(1, 3)).reshape(-1)
    # Robust normalise to [0,1] then map to [amin, amax].
    lo = float(np.percentile(blocks, 5))
    hi = float(np.percentile(blocks, 95))
    if hi - lo < 1e-12:
        t = np.full(rows * cols, 0.5, np.float32)
    else:
        t = np.clip((blocks - lo) / (hi - lo), 0.0, 1.0).astype(np.float32)
    return (amin + t * (amax - amin)).astype(np.float32)


def scale_amplitudes(A: float, mask: np.ndarray) -> np.ndarray:
    """Broadcast scalar half-spacing A through per-module mask → (N,) float32."""
    return (float(A) * np.asarray(mask, np.float32)).astype(np.float32)


# ---------------------------------------------------------------- procedural bg
def procedural_bg(
    height: int,
    width: int,
    kvis: bytes,
    *,
    amp: float = 10.0,
    sigma: float = 8.0,
    rgb: bool = False,
) -> np.ndarray:
    """Keyed low-frequency background.  Deterministic given K_vis + size.

    Default returns float32 (H,W) zero-mean field with std ~ amp/sqrt(2) after
    blur, clipped conceptually for the encoder to add under the level budget
    (``amp`` should stay << level spacing * c0; tests check amp bound).

    If ``rgb=True``, returns uint8 (H,W,3) in the red/black brand palette
    (near-black base + red-tinted low-frequency wash) for optional look comps.
    """
    H, W = int(height), int(width)
    if H < 1 or W < 1:
        raise ValueError("height/width must be >= 1")
    raw = _ks(kvis, b"look/bg", H * W).astype(np.float32) / 255.0 - 0.5
    field = _gauss_blur(raw.reshape(H, W), float(sigma))
    # Renormalise to target amplitude (mean abs).
    mad = float(np.mean(np.abs(field))) + 1e-8
    field = field * (float(amp) / mad)
    if not rgb:
        return field.astype(np.float32)
    # Map to brand: bg + red channel wash.
    base = np.array(BG, np.float32)
    red = np.array(RED, np.float32)
    # field in ~[-amp, amp] → t in [0,1]
    t = np.clip(0.5 + field / (2.0 * max(amp, 1e-6)), 0.0, 1.0)[..., None]
    # Keep wash subtle so it doesn't fight level decode when used as float;
    # for RGB preview blend 15% toward red.
    rgb_f = base + t * (red - base) * 0.15
    return np.clip(np.rint(rgb_f), 0, 255).astype(np.uint8)


# ---------------------------------------------------------------- skeleton
def default_n_marks(rows: int, cols: int) -> int:
    """Suggested mark count: max(8, rows*cols // 64)."""
    return max(8, (int(rows) * int(cols)) // 64)


def skeleton_points(
    seed: bytes,
    rows: int,
    cols: int,
    n_marks: int = 16,
) -> tuple[np.ndarray, np.ndarray]:
    """Sparse red-X alignment marks in module coordinates.

    Parameters
    ----------
    seed : bytes
        **Must be K_vis (32 bytes)**, not the public header seed.  Same bytes
        on encode and decode (sync contract).
    rows, cols : grid size in modules.
    n_marks : number of marks (default 16).  Use ``default_n_marks(rows, cols)``
        for density scaling.

    Returns
    -------
    (y_mod, x_mod) : int32 arrays length n_marks, row/col module indices.
        Positions are a keyed sample without replacement over the grid
        (excluding a 1-module margin when the grid is large enough).
        Compatible with ``locate_grid``: treat marks as known pilot-like
        anchors at module centres ``(origin + (y+0.5)*m, origin + (x+0.5)*m)``.
    """
    if len(seed) != 32:
        raise ValueError(
            "skeleton seed must be K_vis (32 bytes), not the 16-byte public header seed"
        )
    rows, cols = int(rows), int(cols)
    n_marks = int(n_marks)
    if rows < 1 or cols < 1:
        raise ValueError("rows/cols must be >= 1")
    # Margin so marks aren't on the extreme edge (helps search windows).
    margin = 1 if rows >= 4 and cols >= 4 else 0
    ys = np.arange(margin, rows - margin) if rows - 2 * margin >= 1 else np.arange(rows)
    xs = np.arange(margin, cols - margin) if cols - 2 * margin >= 1 else np.arange(cols)
    # All candidate module indices in the interior.
    yy, xx = np.meshgrid(ys, xs, indexing="ij")
    cand_y = yy.reshape(-1).astype(np.int32)
    cand_x = xx.reshape(-1).astype(np.int32)
    n_cand = cand_y.size
    if n_marks < 1:
        raise ValueError("n_marks must be >= 1")
    if n_marks > n_cand:
        raise ValueError("n_marks=%d > candidates=%d" % (n_marks, n_cand))
    # Keyed permutation of candidates.
    keys = np.frombuffer(_ks(seed, b"look/skeleton", 4 * n_cand).tobytes()[: 4 * n_cand], "<u4")
    order = np.argsort(keys, kind="stable")
    pick = order[:n_marks]
    return cand_y[pick].astype(np.int32), cand_x[pick].astype(np.int32)


def skeleton_mask(
    seed: bytes,
    rows: int,
    cols: int,
    n_marks: int = 16,
) -> np.ndarray:
    """Bool mask shape (rows, cols) — True where a skeleton mark sits.

    ``seed`` must be K_vis (32 bytes).  See ``skeleton_points``.
    """
    y, x = skeleton_points(seed, rows, cols, n_marks=n_marks)
    m = np.zeros((int(rows), int(cols)), dtype=bool)
    m[y, x] = True
    return m


def stamp_skeleton(
    img: np.ndarray,
    y_mod: np.ndarray,
    x_mod: np.ndarray,
    module_px: int,
    *,
    origin_y: int = 0,
    origin_x: int = 0,
    color=RED,
    thickness_frac: float = 0.35,
) -> np.ndarray:
    """Stamp small red-X marks at module centres onto an RGB uint8 image.

    Returns a copy.  Mark size ≈ thickness_frac * module_px (min 3).
    """
    out = np.array(img, dtype=np.uint8, copy=True)
    if out.ndim != 3 or out.shape[2] != 3:
        raise ValueError("img must be HxWx3 uint8")
    m = int(module_px)
    size = max(3, int(round(m * float(thickness_frac) * 2)))
    if size % 2 == 0:
        size += 1
    # Build one AA X via PIL.
    ss = 4
    big = ss * size
    im = Image.new("RGBA", (big, big), (0, 0, 0, 0))
    draw = ImageDraw.Draw(im)
    t = max(ss, big // 5)
    inset = t // 2
    col = tuple(int(c) for c in color) + (255,)
    draw.line([(inset, inset), (big - 1 - inset, big - 1 - inset)], fill=col, width=t)
    draw.line([(big - 1 - inset, inset), (inset, big - 1 - inset)], fill=col, width=t)
    mark = np.asarray(im.resize((size, size), Image.LANCZOS))
    alpha = mark[..., 3:4].astype(np.float32) / 255.0
    rgb = mark[..., :3].astype(np.float32)
    half = size // 2
    H, W = out.shape[:2]
    for ym, xm in zip(np.asarray(y_mod).tolist(), np.asarray(x_mod).tolist()):
        cy = int(origin_y) + int(ym) * m + m // 2
        cx = int(origin_x) + int(xm) * m + m // 2
        y0, x0 = cy - half, cx - half
        y1, x1 = y0 + size, x0 + size
        # clip
        sy0, sx0 = max(0, -y0), max(0, -x0)
        sy1 = size - max(0, y1 - H)
        sx1 = size - max(0, x1 - W)
        dy0, dx0 = max(0, y0), max(0, x0)
        dy1, dx1 = min(H, y1), min(W, x1)
        if dy0 >= dy1 or dx0 >= dx1:
            continue
        patch = out[dy0:dy1, dx0:dx1].astype(np.float32)
        a = alpha[sy0:sy1, sx0:sx1]
        src = rgb[sy0:sy1, sx0:sx1]
        out[dy0:dy1, dx0:dx1] = np.clip(patch * (1 - a) + src * a, 0, 255).astype(np.uint8)
    return out
